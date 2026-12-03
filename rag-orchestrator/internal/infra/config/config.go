package config

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// Research-backed defaults for RAG retrieval parameters.
// Sources:
// - EMNLP 2024: "Searching for Best Practices in RAG"
// - Microsoft RAG Techniques Guide
// - Databricks Long Context RAG Performance
const (
	defaultRAGSearchLimit   = 50   // Standard for pre-ranking pool
	defaultRAGQuotaOriginal = 5    // Within 5-10 optimal range
	defaultRAGQuotaExpanded = 5    // Within 5-10 optimal range
	defaultRAGRRFK          = 60.0 // Standard RRF constant

	// defaultCoverageSampleIntervalMinutes paces the corpus census gauge.
	// Corpus drift moves on the scale of a re-index, not a request, so a
	// quarter hour is far finer than the signal needs while keeping the
	// grouped COUNT off rag-db's hot path.
	defaultCoverageSampleIntervalMinutes = 15
)

// Application-specific defaults for temporal boost.
// These values should be tuned via A/B testing.
const (
	defaultTemporalBoost6h  = float32(1.3)  // 30% boost for 0-6 hours
	defaultTemporalBoost12h = float32(1.15) // 15% boost for 6-12 hours
	defaultTemporalBoost18h = float32(1.05) // 5% boost for 12-18 hours
)

// Re-ranking defaults (research-backed).
// Sources:
// - Pinecone: +15-30% NDCG@10 improvement with cross-encoder
// - ZeroEntropy: -35% LLM hallucinations
const (
	defaultRerankEnabled = true                              // Enabled by default per user preference
	defaultRerankModel   = "cl-nagoya/ruri-v3-reranker-310m" // ModernBERT-ja, adopted after the 2026-09 A/B eval
	defaultRerankTopK    = 10                                // Hits kept after reranking

	// defaultRerankMaxCandidates is how many hits are sent to the
	// cross-encoder. It is deliberately larger than TopK: capping the input at
	// TopK meant a hit ranked 11th by retrieval could never be promoted, which
	// is the whole point of the stage.
	//
	// The value mirrors what the server derives from its own budget
	// (RERANK_SERVER_TIMEOUT / 250ms per candidate = 40), so an oversize batch
	// is rejected up front instead of running into the deadline mid-inference.
	//
	// Latency trade-off, measured on the CPU reranker: ~15 candidates run at
	// p95 3.8s, 30 candidates at 14-17s — well past a 10s budget, which is why
	// the server also checks the deadline at chunk boundaries and returns what
	// it has. A deployment on slower hardware, or one that wants a snappier
	// answer, should lower RERANK_MAX_CANDIDATES rather than raise
	// RERANK_TIMEOUT. Whatever the value, it must stay at or above
	// RERANK_TOP_K, or hits the cross-encoder scored are dropped before they
	// can be returned.
	defaultRerankMaxCandidates = 40

	// rerankServerTimeoutSeconds is the rerank server's own total budget
	// (RERANK_SERVER_TIMEOUT), semaphore wait included. The client's timeout
	// has to sit above it: with the client giving up first, a
	// slow-but-successful rerank turns into a fallback to retrieval order that
	// neither side can explain. The margin covers network and marshalling, not
	// inference — the server enforces its own deadline.
	rerankServerTimeoutSeconds = 10
	defaultRerankTimeout       = rerankServerTimeoutSeconds + 5 // Seconds
)

// Hybrid search defaults (research-backed).
// Sources:
// - Weaviate/LlamaIndex: RRF fusion with k=60
const (
	defaultHybridSearchEnabled = true // Enabled by default per user preference
	defaultHybridBM25Limit     = 50   // Match vector search limit
)

// Dynamic language allocation default.
// When enabled, selects top N chunks by score regardless of language (JA/EN).
const (
	defaultDynamicLanguageAllocationEnabled = true // Dynamic score-based allocation by default
)

// DB pool defaults.
const (
	defaultDBMaxConns int32 = 20
	defaultDBMinConns int32 = 5
)

// RAG answer quality defaults.
const (
	defaultRAGMinAnswerLength = 800 // Minimum rune count for quality answers
	// defaultArticleContextTokens is the article chunk budget of an
	// article-scoped prompt, wrapper included. Measured against real late-chunk
	// questions: about twenty relevance-selected chunks answered better than
	// the whole article.
	defaultArticleContextTokens = 1800

	// promptBudgetSafetyMargin and correctiveRetryMaxTokens mirror internal/domain
	// (infra cannot import domain); config_test pins them against drift.
	promptBudgetSafetyMargin = 1024
)

func correctiveRetryMaxTokens(base int) int {
	return base + max(256, base/2)
}

// Cache defaults.
const (
	defaultCacheSize = 256
	defaultCacheTTL  = 10 // minutes
)

// ServerConfig holds server-related settings.
type ServerConfig struct {
	Port        string
	ConnectPort string
}

// DBConfig holds database connection settings.
type DBConfig struct {
	Host     string
	Port     string
	User     string
	Password string
	Name     string
	SSLMode  string
	MaxConns int32
	MinConns int32
}

// DSN returns the PostgreSQL connection string.
func (c DBConfig) DSN() string {
	return fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=%s",
		c.User, c.Password, c.Host, c.Port, c.Name, c.SSLMode)
}

// EmbedderConfig holds embedder (Ollama) settings.
type EmbedderConfig struct {
	URL            string
	Model          string
	Timeout        int    // Seconds
	InferenceToken string // InferenceAuthConfig.Token

	// AllowedOverrideOrigins is the static allowlist of origins
	// (scheme://host[:port]) the X-Embedder-URL request header may point
	// at (hyper-boost backfill support). Anything not an exact match is
	// rejected — see internal/adapter/rag_http/handler.go. Defaults to the
	// hyper-boost container's fixed origin (internal/backfill/hyperboost.go).
	AllowedOverrideOrigins []string
}

// AugurConfig holds Knowledge Augur (LLM generator) settings.
type AugurConfig struct {
	URL             string
	EndpointPurpose string // "news_mtls" or "authenticated_proxy". Empty defaults to "news_mtls" for URL "https://news-creator:9443", otherwise "authenticated_proxy".
	Model           string
	Timeout         int    // Seconds
	InferenceToken  string // InferenceAuthConfig.Token
}

// InferenceAuthConfig is the bearer credential presented to the
// token-protected inference proxies: embedding-proxy, rerank-local, and the
// generation proxy when Augur is reached as an authenticated_proxy. One secret
// serves all three. Enabled is false only for an explicit
// INFERENCE_AUTH=disabled, never because the token file is missing.
type InferenceAuthConfig struct {
	Enabled bool
	Token   string
}

// minInferenceTokenLen is rerank-server's floor for the same shared secret; a
// shorter token would boot here and then be refused by rerank-local.
const minInferenceTokenLen = 16

// LoadInferenceAuth reads the inference bearer. It is exported for the
// backfill CLI, which embeds through the same embedding-proxy as the server.
func LoadInferenceAuth() (InferenceAuthConfig, error) {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("INFERENCE_AUTH")), "disabled") {
		return InferenceAuthConfig{Enabled: false}, nil
	}

	path := strings.TrimSpace(os.Getenv("INFERENCE_SERVICE_TOKEN_FILE"))
	if path == "" {
		return InferenceAuthConfig{}, errors.New("config: INFERENCE_SERVICE_TOKEN_FILE is required (embedding-proxy and rerank-local reject requests without the bearer); " +
			"set INFERENCE_AUTH=disabled to call the inference proxies without one")
	}

	data, err := os.ReadFile(path) // #nosec G304 G703 -- operator-configured secret path from INFERENCE_SERVICE_TOKEN_FILE, not request input
	if err != nil {
		return InferenceAuthConfig{}, fmt.Errorf("config: read INFERENCE_SERVICE_TOKEN_FILE %s: %w", path, err)
	}
	token := strings.TrimRight(string(data), "\r\n")
	if err := validateAuthToken(token, minInferenceTokenLen); err != nil {
		return InferenceAuthConfig{}, fmt.Errorf("config: token from INFERENCE_SERVICE_TOKEN_FILE %s: %w", path, err)
	}
	return InferenceAuthConfig{Enabled: true, Token: token}, nil
}

// EmbedderExternalURL is the configured embedding-proxy, the only embedder
// origin trusted with the inference bearer.
func EmbedderExternalURL() string {
	return getEnvWithAlt("EMBEDDER_EXTERNAL", "EMBEDDER_EXTERNAL_URL", "http://embedding-proxy:11436")
}

// SearchConfig holds the connection settings for search-indexer's REST
// /v1/search. It is served only on the mTLS listener (:9443); plaintext :9300
// answers health checks and nothing else, so there is no plaintext URL to fall
// back to. The cert material is the same in-process leaf the data-hub client
// presents.
type SearchConfig struct {
	IndexerURL string
	Timeout    int // Seconds
	CertFile   string
	KeyFile    string
	CAFile     string
}

func loadSearch() SearchConfig {
	url := getEnv("SEARCH_INDEXER_URL", "https://search-indexer:9443")
	if !strings.HasPrefix(url, "https://") {
		panic(fmt.Sprintf("config: SEARCH_INDEXER_URL must be an https:// URL (e.g. https://search-indexer:9443), got %q; "+
			"search-indexer serves /v1/search only on its mTLS listener", url))
	}

	cfg := SearchConfig{
		IndexerURL: url,
		Timeout:    getEnvInt("SEARCH_INDEXER_TIMEOUT", 10),
		CertFile:   os.Getenv("MTLS_CERT_FILE"),
		KeyFile:    os.Getenv("MTLS_KEY_FILE"),
		CAFile:     os.Getenv("MTLS_CA_FILE"),
	}
	if cfg.CertFile == "" || cfg.KeyFile == "" || cfg.CAFile == "" {
		panic("config: SEARCH_INDEXER_URL requires MTLS_CERT_FILE, MTLS_KEY_FILE and MTLS_CA_FILE " +
			"(search-indexer admits only allowlisted client certificates)")
	}
	return cfg
}

// QueryExpansionConfig holds query expansion settings.
type QueryExpansionConfig struct {
	URL            string
	Timeout        int // Seconds — used for legacy query expansion
	PlannerTimeout int // Seconds — used for LLM query planner (thinking mode, longer)
}

// RAGConfig holds RAG retrieval parameters.
type RAGConfig struct {
	SearchLimit                      int
	QuotaOriginal                    int
	QuotaExpanded                    int
	RRFK                             float64
	MaxChunks                        int
	MaxTokens                        int
	MorningLetterMaxTokens           int
	MaxPromptTokens                  int
	LLMNumCtx                        int
	ArticleContextTokens             int
	Locale                           string
	PromptVersion                    string
	DynamicLanguageAllocationEnabled bool
	MinAnswerLength                  int
	// CoverageSampleIntervalMinutes paces the corpus census gauge. It reads
	// rag-db, so it is a knob rather than a constant; the default is slow
	// enough that a single grouped COUNT every quarter hour is noise against
	// the indexing load.
	CoverageSampleIntervalMinutes int
}

// QualityGateConfig holds retrieval quality gate settings.
type QualityGateConfig struct {
	Enabled           bool
	GoodThreshold     float32
	MarginalThreshold float32
	MinContexts       int
}

// RerankConfig holds cross-encoder reranking settings.
type RerankConfig struct {
	Enabled bool
	URL     string
	Model   string
	// AuthToken is the bearer token for rerank-local (InferenceAuthConfig.Token).
	AuthToken string
	// TopK is how many hits survive the stage; MaxCandidates is how many are
	// scored. See defaultRerankMaxCandidates for the latency trade-off.
	TopK          int
	MaxCandidates int
	Timeout       int // Seconds
}

// HybridConfig holds hybrid search (BM25+vector) settings.
type HybridConfig struct {
	Enabled    bool
	BM25Limit  int
	BM25Source string // "meilisearch" (default) or "postgres" (in-DB tsvector hybrid)
}

// TemporalConfig holds temporal boost settings.
type TemporalConfig struct {
	Boost6h  float32
	Boost12h float32
	Boost18h float32
}

// BackendConfig holds connection settings for peers reached over plain HTTP.
//
// URL and ConnectURL are gone. They pointed at http://alt-backend:9102, which
// the 3-binary split (ADR-000954 D1) turned into an admin-only operator
// listener: neither the REST /v1/internal routes nor BackendInternalService
// are served there any more. Everything backed by alt_db now lives behind
// alt-data-hub's mTLS listener — see DataHubConfig.
type BackendConfig struct {
	Timeout        int    // Seconds
	RecapWorkerURL string // recap-worker REST base URL for letter fetching
}

// DataHubConfig holds the connection settings for
// services.datahub.v1.DataHubService on alt-data-hub (ADR-000954 D3/D7,
// package renamed by ADR-000955). This is the only route rag-orchestrator
// has to alt_db.
//
// Every field is required, and loadDataHub panics when one is missing. There
// is no "plaintext mode" to fall back to: the plaintext surface this service
// used to call is gone, so an unset variable can only produce requests to a
// listener that will refuse them. Failing at startup makes a forgotten compose
// variable a container that does not come up, instead of one that comes up and
// answers every tag-cloud query with an error (CLAUDE.md rules 8/9).
type DataHubConfig struct {
	// MTLSURL is the Connect-RPC base URL, e.g. https://alt-data-hub:9443.
	MTLSURL string
	// ServerName pins tls.Config.ServerName when set. Empty means crypto/tls
	// derives it from MTLSURL's host, which is correct for the compose
	// default because alt-data-hub's leaf carries CERT_SANS=alt-data-hub.
	ServerName string
	// Cert material — the same pki-agent-provisioned leaf the inbound
	// listener presents (PeerIdentityConfig), used here as a client cert.
	CertFile string
	KeyFile  string
	CAFile   string
	// Timeout in seconds for a single RPC.
	Timeout int
}

func loadDataHub(timeout int) DataHubConfig {
	url, ok := os.LookupEnv("DATAHUB_MTLS_URL")
	if !ok || url == "" {
		panic("config: DATAHUB_MTLS_URL must be set (e.g. https://alt-data-hub:9443); " +
			"the plaintext alt-backend internal surface it replaces no longer exists (ADR-000954)")
	}
	if !strings.HasPrefix(url, "https://") {
		panic(fmt.Sprintf("config: DATAHUB_MTLS_URL must be an https:// URL, got %q; "+
			"alt-data-hub requires and verifies a peer certificate on every request", url))
	}

	cfg := DataHubConfig{
		MTLSURL:    url,
		ServerName: os.Getenv("DATAHUB_MTLS_SERVER_NAME"),
		CertFile:   os.Getenv("MTLS_CERT_FILE"),
		KeyFile:    os.Getenv("MTLS_KEY_FILE"),
		CAFile:     os.Getenv("MTLS_CA_FILE"),
		Timeout:    timeout,
	}
	if cfg.CertFile == "" || cfg.KeyFile == "" || cfg.CAFile == "" {
		panic("config: DATAHUB_MTLS_URL requires MTLS_CERT_FILE, MTLS_KEY_FILE and MTLS_CA_FILE " +
			"(the client certificate is the only credential alt-data-hub accepts)")
	}
	return cfg
}

// CacheConfig holds answer cache settings.
type CacheConfig struct {
	Size int // Max entries
	TTL  int // Minutes
}

// PeerIdentityMode selects how the Connect-RPC listener authenticates its
// callers. It is a required setting: "disabled" must be an explicit operator
// choice, never inferred from an unset variable (CLAUDE.md rules 8/9).
type PeerIdentityMode string

const (
	// PeerIdentityMTLS terminates TLS with RequireAndVerifyClientCert and
	// only admits peers whose cert CN is in the allowlist, so X-Alt-User-Id
	// is trusted only from verified callers.
	PeerIdentityMTLS PeerIdentityMode = "mtls"
	// PeerIdentityDisabled keeps the plaintext h2c listener with no peer
	// verification — an explicit opt-out that relies on network policy.
	PeerIdentityDisabled PeerIdentityMode = "disabled"
)

// PeerIdentityConfig holds inbound peer-authentication settings for the
// Connect-RPC listener. Cert/key/CA paths reuse the MTLS_* env vars already
// used for this service's outbound mTLS client (httpclient/mtls.go) — the
// pki-agent-provisioned leaf serves both directions.
type PeerIdentityConfig struct {
	Mode         PeerIdentityMode
	CertFile     string
	KeyFile      string
	CAFile       string
	AllowedPeers []string // client-cert CNs admitted by PeerIdentityMiddleware
}

func loadPeerIdentity() PeerIdentityConfig {
	raw, ok := os.LookupEnv("PEER_IDENTITY_MODE")
	if !ok {
		panic(`config: PEER_IDENTITY_MODE must be set ("mtls" or "disabled"); disabled must be an explicit choice, not inferred from an unset variable`)
	}
	switch PeerIdentityMode(raw) {
	case PeerIdentityDisabled:
		return PeerIdentityConfig{Mode: PeerIdentityDisabled}
	case PeerIdentityMTLS:
		cfg := PeerIdentityConfig{
			Mode:         PeerIdentityMTLS,
			CertFile:     os.Getenv("MTLS_CERT_FILE"),
			KeyFile:      os.Getenv("MTLS_KEY_FILE"),
			CAFile:       os.Getenv("MTLS_CA_FILE"),
			AllowedPeers: getEnvCSV("PEER_IDENTITY_ALLOWED_PEERS", nil),
		}
		if cfg.CertFile == "" || cfg.KeyFile == "" || cfg.CAFile == "" {
			panic("config: PEER_IDENTITY_MODE=mtls requires MTLS_CERT_FILE, MTLS_KEY_FILE and MTLS_CA_FILE")
		}
		if len(cfg.AllowedPeers) == 0 {
			panic("config: PEER_IDENTITY_MODE=mtls requires a non-empty PEER_IDENTITY_ALLOWED_PEERS allowlist")
		}
		return cfg
	default:
		panic(fmt.Sprintf("config: invalid PEER_IDENTITY_MODE %q (want %q or %q)", raw, PeerIdentityMTLS, PeerIdentityDisabled))
	}
}

// APIAuthConfig holds caller authentication configuration for the :9010 listener.
type APIAuthConfig struct {
	Token   string
	Enabled bool
}

const minAPITokenLen = 24

var rfc6750TokenRegex = regexp.MustCompile(`^[A-Za-z0-9\-._~+/]+=*$`)

func validateAuthToken(token string, minLength int) error {
	if len(token) < minLength {
		return fmt.Errorf("must be at least %d characters, got %d", minLength, len(token))
	}
	if !rfc6750TokenRegex.MatchString(token) {
		return errors.New("contains invalid characters (must be RFC 6750 b64 alphabet)")
	}
	return nil
}

// ResolveAPIAuth resolves the API authentication token following server config semantics.
// It checks RAG_API_AUTH ("disabled" returns ("", false, nil)),
// RAG_API_TOKEN_FILE (must be readable, >= 24 chars, valid RFC6750),
// and RAG_API_TOKEN (>= 24 chars, valid RFC6750).
func ResolveAPIAuth() (APIAuthConfig, error) {
	authEnv := strings.TrimSpace(os.Getenv("RAG_API_AUTH"))
	if strings.EqualFold(authEnv, "disabled") {
		return APIAuthConfig{Token: "", Enabled: false}, nil
	}

	if path := strings.TrimSpace(os.Getenv("RAG_API_TOKEN_FILE")); path != "" {
		data, err := os.ReadFile(path) // #nosec G304 G703 -- path is operator-configured secret path from RAG_API_TOKEN_FILE
		if err != nil {
			return APIAuthConfig{}, fmt.Errorf("read RAG_API_TOKEN_FILE %s: %w", path, err)
		}

		token := strings.TrimRight(string(data), "\r\n")
		if err := validateAuthToken(token, minAPITokenLen); err != nil {
			return APIAuthConfig{}, fmt.Errorf("token from RAG_API_TOKEN_FILE: %w", err)
		}
		return APIAuthConfig{Token: token, Enabled: true}, nil
	}

	if rawToken := os.Getenv("RAG_API_TOKEN"); rawToken != "" {
		token := strings.TrimRight(rawToken, "\r\n")
		if err := validateAuthToken(token, minAPITokenLen); err != nil {
			return APIAuthConfig{}, fmt.Errorf("RAG_API_TOKEN: %w", err)
		}
		return APIAuthConfig{Token: token, Enabled: true}, nil
	}

	return APIAuthConfig{}, errors.New("RAG_API_TOKEN_FILE or RAG_API_TOKEN is required; set RAG_API_AUTH=disabled to run the :9010 listener without authentication")
}

func loadAPIAuth() APIAuthConfig {
	cfg, err := ResolveAPIAuth()
	if err != nil {
		panic(fmt.Sprintf("config: %v", err))
	}
	return cfg
}

// Config is the top-level configuration, organized by concern.
type Config struct {
	Env                     string
	LLMBackend              string
	Server                  ServerConfig
	DB                      DBConfig
	Embedder                EmbedderConfig
	Augur                   AugurConfig
	Search                  SearchConfig
	QueryExpansion          QueryExpansionConfig
	RAG                     RAGConfig
	QualityGate             QualityGateConfig
	Rerank                  RerankConfig
	Hybrid                  HybridConfig
	Temporal                TemporalConfig
	Backend                 BackendConfig
	DataHub                 DataHubConfig
	Cache                   CacheConfig
	PeerIdentity            PeerIdentityConfig
	APIAuth                 APIAuthConfig
	InferenceAuth           InferenceAuthConfig
	SovereignEventTokenFile string
	SovereignEventAuth      string
}

// LoadDBConfig loads database settings using the same environment variables
// as Load(), returning an explicit error instead of panicking when required
// credentials are missing.
func LoadDBConfig() (DBConfig, error) {
	password, err := loadSecret("DB_PASSWORD", "DB_PASSWORD_FILE")
	if err != nil {
		return DBConfig{}, err
	}
	if strings.TrimSpace(password) == "" {
		return DBConfig{}, errors.New("config: DB_PASSWORD or DB_PASSWORD_FILE must be non-empty")
	}
	cfg := DBConfig{
		Host:     getEnv("DB_HOST", "rag-db"),
		Port:     getEnv("DB_PORT", "5432"),
		User:     getEnv("DB_USER", "rag_user"),
		Password: password,
		Name:     getEnv("DB_NAME", "rag_db"),
		SSLMode:  getEnv("DB_SSL_MODE", "disable"),
		MaxConns: getEnvInt32("DB_MAX_CONNS", defaultDBMaxConns),
		MinConns: getEnvInt32("DB_MIN_CONNS", defaultDBMinConns),
	}
	if strings.TrimSpace(cfg.Host) == "" || strings.TrimSpace(cfg.Port) == "" ||
		strings.TrimSpace(cfg.User) == "" || strings.TrimSpace(cfg.Name) == "" {
		return DBConfig{}, errors.New("config: DB_HOST, DB_PORT, DB_USER, and DB_NAME must be non-empty")
	}
	return cfg, nil
}

// LoadEmbedderConfig loads embedder settings and inference bearer credentials
// using the same environment variables as Load().
func LoadEmbedderConfig() (EmbedderConfig, error) {
	inferenceAuth, err := LoadInferenceAuth()
	if err != nil {
		return EmbedderConfig{}, err
	}
	return EmbedderConfig{
		URL:                    EmbedderExternalURL(),
		Model:                  getEnv("EMBEDDING_MODEL", "bge-m3"),
		Timeout:                getEnvInt("EMBEDDER_TIMEOUT", 30),
		InferenceToken:         inferenceAuth.Token,
		AllowedOverrideOrigins: getEnvCSV("RAG_EMBEDDER_ALLOWED_OVERRIDE_URLS", []string{"http://backfill-hyperboost:11434"}),
	}, nil
}

func Load() *Config {
	inferenceAuth, err := LoadInferenceAuth()
	if err != nil {
		panic(err.Error())
	}
	dbCfg, err := LoadDBConfig()
	if err != nil {
		panic(err.Error())
	}
	embedderCfg, err := LoadEmbedderConfig()
	if err != nil {
		panic(err.Error())
	}

	ragMaxTokens := getEnvInt("RAG_DEFAULT_MAX_TOKENS", 3072)
	morningLetterMaxTokens := getEnvInt("MORNING_LETTER_MAX_TOKENS", 4096)
	llmNumCtx := loadLLMNumCtx(ragMaxTokens, morningLetterMaxTokens)

	return &Config{
		Env:        getEnv("ENV", "development"),
		LLMBackend: getEnv("LLM_BACKEND", "ollama"),
		Server: ServerConfig{
			Port:        getEnv("PORT", "9010"),
			ConnectPort: getEnv("CONNECT_PORT", "9011"),
		},
		DB:       dbCfg,
		Embedder: embedderCfg,
		Augur: AugurConfig{
			URL:             getEnvWithAlt("AUGUR_EXTERNAL", "AUGUR_EXTERNAL_URL", "https://news-creator:9443"),
			EndpointPurpose: getEnv("AUGUR_ENDPOINT_PURPOSE", ""),
			Model:           getEnv("AUGUR_KNOWLEDGE_MODEL", "gemma4-e4b-12k"),
			Timeout:         getEnvInt("OLLAMA_TIMEOUT", 300),
			InferenceToken:  inferenceAuth.Token,
		},
		Search: loadSearch(),
		QueryExpansion: QueryExpansionConfig{
			URL:            getEnv("QUERY_EXPANSION_URL", "https://news-creator:9443"),
			Timeout:        getEnvInt("QUERY_EXPANSION_TIMEOUT", 3),
			PlannerTimeout: getEnvInt("QUERY_PLANNER_TIMEOUT", 60),
		},
		RAG: RAGConfig{
			SearchLimit:                      getEnvInt("RAG_SEARCH_LIMIT", defaultRAGSearchLimit),
			QuotaOriginal:                    getEnvInt("RAG_QUOTA_ORIGINAL", defaultRAGQuotaOriginal),
			QuotaExpanded:                    getEnvInt("RAG_QUOTA_EXPANDED", defaultRAGQuotaExpanded),
			RRFK:                             getEnvFloat64("RAG_RRF_K", defaultRAGRRFK),
			MaxChunks:                        getEnvInt("RAG_DEFAULT_MAX_CHUNKS", defaultRerankTopK),
			MaxTokens:                        ragMaxTokens,
			MorningLetterMaxTokens:           morningLetterMaxTokens,
			MaxPromptTokens:                  getEnvInt("RAG_MAX_PROMPT_TOKENS", 6000),
			LLMNumCtx:                        llmNumCtx,
			ArticleContextTokens:             getEnvInt("RAG_ARTICLE_CONTEXT_TOKENS", defaultArticleContextTokens),
			Locale:                           getEnv("RAG_DEFAULT_LOCALE", "ja"),
			PromptVersion:                    getEnv("RAG_PROMPT_VERSION", "alpha-v1"),
			DynamicLanguageAllocationEnabled: getEnvBool("RAG_DYNAMIC_LANGUAGE_ALLOCATION", defaultDynamicLanguageAllocationEnabled),
			MinAnswerLength:                  getEnvInt("RAG_MIN_ANSWER_LENGTH", defaultRAGMinAnswerLength),
			CoverageSampleIntervalMinutes:    getEnvInt("RAG_COVERAGE_SAMPLE_INTERVAL_MINUTES", defaultCoverageSampleIntervalMinutes),
		},
		QualityGate: QualityGateConfig{
			Enabled:           getEnvBool("RAG_QUALITY_GATE_ENABLED", true),
			GoodThreshold:     float32(getEnvFloat64("RAG_QUALITY_THRESHOLD_GOOD", 0.5)),
			MarginalThreshold: float32(getEnvFloat64("RAG_QUALITY_THRESHOLD_MARGINAL", 0.25)),
			MinContexts:       getEnvInt("RAG_QUALITY_MIN_CONTEXTS", 3),
		},
		Rerank: RerankConfig{
			Enabled:       getEnvBool("RERANK_ENABLED", defaultRerankEnabled),
			URL:           getEnv("RERANK_URL", "http://rerank-local:8080"),
			Model:         getEnv("RERANK_MODEL", defaultRerankModel),
			AuthToken:     inferenceAuth.Token,
			TopK:          getEnvInt("RERANK_TOP_K", defaultRerankTopK),
			MaxCandidates: getEnvInt("RERANK_MAX_CANDIDATES", defaultRerankMaxCandidates),
			Timeout:       getEnvInt("RERANK_TIMEOUT", defaultRerankTimeout),
		},
		Hybrid: HybridConfig{
			Enabled:    getEnvBool("HYBRID_SEARCH_ENABLED", defaultHybridSearchEnabled),
			BM25Limit:  getEnvInt("HYBRID_BM25_LIMIT", defaultHybridBM25Limit),
			BM25Source: getEnv("HYBRID_BM25_SOURCE", "meilisearch"),
		},
		Temporal: TemporalConfig{
			Boost6h:  getEnvFloat32("TEMPORAL_BOOST_6H", defaultTemporalBoost6h),
			Boost12h: getEnvFloat32("TEMPORAL_BOOST_12H", defaultTemporalBoost12h),
			Boost18h: getEnvFloat32("TEMPORAL_BOOST_18H", defaultTemporalBoost18h),
		},
		Backend: BackendConfig{
			Timeout: getEnvInt("ALT_BACKEND_TIMEOUT", 30),
			// recap-worker listens on 9005 (compose/recap.yaml, and every other
			// consumer's default). Resolved here so DI never silently
			// falls back to a hardcoded URL (CLAUDE.md rule 8/9).
			RecapWorkerURL: getEnv("RECAP_WORKER_URL", "http://recap-worker:9005"),
		},
		DataHub: loadDataHub(getEnvInt("DATAHUB_TIMEOUT", 30)),
		Cache: CacheConfig{
			Size: getEnvInt("RAG_CACHE_SIZE", defaultCacheSize),
			TTL:  getEnvInt("RAG_CACHE_TTL_MINUTES", defaultCacheTTL),
		},
		PeerIdentity:            loadPeerIdentity(),
		APIAuth:                 loadAPIAuth(),
		InferenceAuth:           inferenceAuth,
		SovereignEventTokenFile: getEnv("SOVEREIGN_EVENT_TOKEN_FILE", ""),
		SovereignEventAuth:      getEnv("SOVEREIGN_EVENT_AUTH", ""),
	}
}

func loadLLMNumCtx(ragMaxTokens, morningLetterMaxTokens int) int {
	raw, ok := os.LookupEnv("LLM_NUM_CTX")
	if !ok {
		panic("config: LLM_NUM_CTX must be set to the shared LLM context window (no fallback permitted)")
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		panic("config: LLM_NUM_CTX must be a positive integer, got empty value")
	}
	numCtx, err := strconv.Atoi(trimmed)
	if err != nil || numCtx <= 0 {
		panic(fmt.Sprintf("config: LLM_NUM_CTX must be a positive integer, got %q", raw))
	}
	retryMax := correctiveRetryMaxTokens(ragMaxTokens)
	maxOutput := max(retryMax, morningLetterMaxTokens)
	minCtx := maxOutput + promptBudgetSafetyMargin
	if numCtx <= minCtx {
		panic(fmt.Sprintf("config: LLM_NUM_CTX (%d) must exceed max(correctiveRetryMaxTokens(RAG_DEFAULT_MAX_TOKENS=%d)=%d, MORNING_LETTER_MAX_TOKENS=%d) + safety margin (%d) = %d",
			numCtx, ragMaxTokens, retryMax, morningLetterMaxTokens, promptBudgetSafetyMargin, minCtx))
	}
	return numCtx
}

func getEnv(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok {
		return value
	}
	return fallback
}

func loadSecret(envKey, fileEnvKey string) (string, error) {
	if value, ok := os.LookupEnv(envKey); ok {
		return value, nil
	}

	if filePath, ok := os.LookupEnv(fileEnvKey); ok {
		// #nosec G304 G703 -- path from trusted env var
		content, err := os.ReadFile(filePath)
		if err != nil {
			return "", fmt.Errorf("config: read %s %s: %w", fileEnvKey, filePath, err)
		}
		return strings.TrimSpace(string(content)), nil
	}

	return "", fmt.Errorf("config: %s or %s must be set (no fallback permitted)", envKey, fileEnvKey)
}

func getEnvWithAlt(key, altKey, fallback string) string {
	if value, ok := os.LookupEnv(key); ok {
		return value
	}
	if value, ok := os.LookupEnv(altKey); ok {
		return value
	}
	return fallback
}

// getEnvCSV parses a comma-separated env var into a trimmed, non-empty
// slice. Falls back to a static default when the env var is unset — the
// fallback is never learned or widened automatically (security-boundaries.md:
// allowlists must be static and reviewed).
func getEnvCSV(key string, fallback []string) []string {
	value, ok := os.LookupEnv(key)
	if !ok {
		return fallback
	}
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func getEnvInt(key string, fallback int) int {
	if value, ok := os.LookupEnv(key); ok {
		if parsed, err := strconv.Atoi(value); err == nil {
			return parsed
		}
	}
	return fallback
}

func getEnvInt32(key string, fallback int32) int32 {
	if value, ok := os.LookupEnv(key); ok {
		if parsed, err := strconv.ParseInt(value, 10, 32); err == nil {
			return int32(parsed)
		}
	}
	return fallback
}

func getEnvFloat64(key string, fallback float64) float64 {
	if value, ok := os.LookupEnv(key); ok {
		if parsed, err := strconv.ParseFloat(value, 64); err == nil {
			return parsed
		}
	}
	return fallback
}

func getEnvFloat32(key string, fallback float32) float32 {
	if value, ok := os.LookupEnv(key); ok {
		if parsed, err := strconv.ParseFloat(value, 32); err == nil {
			return float32(parsed)
		}
	}
	return fallback
}

func getEnvBool(key string, fallback bool) bool {
	if value, ok := os.LookupEnv(key); ok {
		if parsed, err := strconv.ParseBool(value); err == nil {
			return parsed
		}
	}
	return fallback
}
