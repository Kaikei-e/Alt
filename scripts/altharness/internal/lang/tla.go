package lang

import (
	"alt/scripts/altharness/internal/canary"
	"alt/scripts/altharness/internal/fsperm"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	tlcVersion       = "1.7.4"
	tlaVariantModule = "Variants"
)

// tlcJarSHA256 is a var only so that fixture repositories can pin a stub jar.
var tlcJarSHA256 = "936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88"

var (
	tlaExpectRE    = regexp.MustCompile(`^\\\* expect: (pass|(?:finding|broken) (?:[A-Z]\w*)|vectors (?:\S+_vectors\.txt))$`)
	tlaAboutRE     = regexp.MustCompile(`^\\\* (.+)$`)
	tlaInvariantRE = regexp.MustCompile(`(?m)^Error: Invariant (\w+) is violated\.$`)
	tlaVectorRE    = regexp.MustCompile(`(?m)^"([A-Z]+\|.*)"$`)
)

var tlaCfgKeywords = map[string]bool{
	"SPECIFICATION": false, "INIT": false, "NEXT": false, "CONSTANT": false, "CONSTANTS": false,
	"CONSTRAINT": false, "CONSTRAINTS": false, "ACTION_CONSTRAINT": false, "ACTION_CONSTRAINTS": false,
	"SYMMETRY": false, "VIEW": false, "CHECK_DEADLOCK": false,
	"INVARIANT": true, "INVARIANTS": true, "PROPERTY": true, "PROPERTIES": true,
}

type tlaCheck struct {
	cfg        string
	module     string
	kind       string
	arg        string
	about      string
	properties []string
}

type tlaModel struct {
	name        string
	dir         string
	checks      []tlaCheck
	conformance []string
}

type tlcTool struct {
	java string
	jar  string
}

// RunTla is scripts/lint/tla.sh: each check must end as its config says, and the code must follow the model.
func RunTla(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	ctx, stdout, stderr, code := prepare(ctx, stdout, stderr)
	if code != 0 {
		return code
	}
	if len(args) > 1 || (len(args) == 1 && args[0] != "tla" && args[0] != "--write-vectors") {
		fmt.Fprintln(stderr, "usage: tla.sh [tla|--write-vectors]")
		return 2
	}
	root, rc := mustRepo(stderr)
	if rc != 0 {
		return rc
	}
	tool, err := resolveTLC()
	if err != nil {
		fmt.Fprintf(stderr, "ERROR: %s\n", err.Error())
		return 1
	}
	models, err := discoverTlaModels(root)
	if err != nil {
		fmt.Fprintf(stderr, "error: %s\n", err.Error())
		return 1
	}
	if len(args) == 1 && args[0] == "--write-vectors" {
		return writeTlaVectors(ctx, root, tool, models, stdout, stderr)
	}

	fmt.Fprintln(stdout, "==> [tla] canary audit (tla-canary)")
	if canary.RunAudit(ctx, []string{"tla-canary", "--jar", tool.jar, "--java-bin", tool.java}, stdout, stderr) != 0 {
		return 1
	}

	failures, findings := 0, 0
	fail := func(where string, err error) {
		failures++
		fmt.Fprintf(stderr, "error: [tla/%s] %s\n", where, err.Error())
	}
	for _, model := range models {
		for _, check := range model.checks {
			where := model.name + "/" + check.cfg
			if err := runTlaCheck(ctx, root, tool, model, check, stdout, stderr); err != nil {
				fail(where, err)
				continue
			}
			switch check.kind {
			case "finding":
				findings++
				fmt.Fprintf(stdout, "OPEN FINDING [tla/%s] today's code breaks %s: %s\n", where, check.arg, check.about)
			case "broken":
				fmt.Fprintf(stdout, "ok [tla/%s] %s catches the broken variant: %s\n", where, check.arg, check.about)
			default:
				fmt.Fprintf(stdout, "ok [tla/%s] %s\n", where, check.about)
			}
		}
		for _, dir := range model.conformance {
			if err := runTlaConformance(ctx, root, dir); err != nil {
				fail(model.name+"/conformance "+dir, err)
				continue
			}
			fmt.Fprintf(stdout, "ok [tla/%s] the code in %s takes the same steps as the model\n", model.name, dir)
		}
	}
	if failures > 0 {
		fmt.Fprintf(stderr, "FAIL: tla (%d failure(s)); see .claude/skills/verify-formal/SKILL.md\n", failures)
		return 1
	}
	fmt.Fprintf(stdout, "PASS: tla (%d model(s), %d open finding(s))\n", len(models), findings)
	return 0
}

func resolveTLC() (tlcTool, error) {
	java, err := exec.LookPath("java")
	if err != nil {
		return tlcTool{}, errors.New("required command not found in PATH: java (version 11 or later)")
	}
	jar := strings.TrimSpace(os.Getenv("TLA2TOOLS_JAR"))
	if jar == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return tlcTool{}, fmt.Errorf("locate tla2tools.jar: %w", err)
		}
		jar = filepath.Join(home, ".local", "lib", "tla2tools-"+tlcVersion+".jar")
	}
	raw, err := os.ReadFile(jar)
	if err != nil {
		return tlcTool{}, fmt.Errorf("read tla2tools.jar (install via `make install-tla`): %w", err)
	}
	sum := sha256.Sum256(raw)
	if got := hex.EncodeToString(sum[:]); got != tlcJarSHA256 {
		return tlcTool{}, fmt.Errorf("%s has sha256 %s, want %s for tlc %s (install via `make install-tla`)", jar, got, tlcJarSHA256, tlcVersion)
	}
	return tlcTool{java: java, jar: jar}, nil
}

func discoverTlaModels(root string) ([]tlaModel, error) {
	dirs, err := filepath.Glob(filepath.Join(root, "specs", "tla", "*"))
	if err != nil {
		return nil, err
	}
	if len(dirs) == 0 {
		return nil, errors.New("no TLA+ models found under specs/tla/")
	}
	models := make([]tlaModel, 0, len(dirs))
	for _, dir := range dirs {
		if err := ensureWithinRepo(root, dir); err != nil {
			return nil, err
		}
		model, err := loadTlaModel(root, dir)
		if err != nil {
			return nil, fmt.Errorf("specs/tla/%s: %w", filepath.Base(dir), err)
		}
		models = append(models, model)
	}
	return models, nil
}

func loadTlaModel(root, dir string) (tlaModel, error) {
	model := tlaModel{name: filepath.Base(dir), dir: dir}
	cfgs, err := filepath.Glob(filepath.Join(dir, "*.cfg"))
	if err != nil {
		return model, err
	}
	if len(cfgs) == 0 {
		return model, errors.New("no .cfg file")
	}
	for _, path := range cfgs {
		check, err := loadTlaCheck(dir, path)
		if err != nil {
			return model, err
		}
		model.checks = append(model.checks, check)
	}
	if err := requireSeenFailing(model.checks); err != nil {
		return model, err
	}
	raw, err := os.ReadFile(filepath.Join(dir, "conformance.txt"))
	if err != nil {
		return model, fmt.Errorf("conformance.txt must list the packages that replay the model: %w", err)
	}
	for _, pkg := range strings.Fields(string(raw)) {
		if err := ensureWithinRepo(root, filepath.Join(root, filepath.FromSlash(pkg))); err != nil {
			return model, fmt.Errorf("conformance.txt: %s: %w", pkg, err)
		}
		model.conformance = append(model.conformance, pkg)
	}
	if len(model.conformance) == 0 {
		return model, errors.New("conformance.txt lists no package")
	}
	return model, nil
}

func loadTlaCheck(dir, path string) (tlaCheck, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return tlaCheck{}, err
	}
	check := tlaCheck{cfg: filepath.Base(path), module: tlaVariantModule}
	lines := strings.Split(string(raw), "\n")
	expect := tlaExpectRE.FindStringSubmatch(lines[0])
	if expect == nil {
		return check, fmt.Errorf(`%s: line 1 must be "\* expect: pass", "finding <Property>", "broken <Property>" or "vectors <path>_vectors.txt"`, check.cfg)
	}
	check.kind, check.arg, _ = strings.Cut(expect[1], " ")
	if len(lines) > 1 {
		if m := tlaAboutRE.FindStringSubmatch(lines[1]); m != nil {
			check.about = m[1]
		}
	}
	if check.about == "" {
		return check, fmt.Errorf("%s: line 2 must say in one plain sentence what the check shows", check.cfg)
	}
	if own := strings.TrimSuffix(check.cfg, ".cfg"); isRegFile(filepath.Join(dir, own+".tla")) {
		check.module = own
	}
	check.properties = tlaCfgProperties(lines)
	if check.kind == "pass" && len(check.properties) == 0 {
		return check, fmt.Errorf("%s checks no property", check.cfg)
	}
	if (check.kind == "finding" || check.kind == "broken") && !slices.Equal(check.properties, []string{check.arg}) {
		return check, fmt.Errorf("%s must check only %s, so that the violation has one meaning", check.cfg, check.arg)
	}
	return check, nil
}

func tlaCfgProperties(lines []string) []string {
	var props []string
	collecting := false
	for _, line := range lines {
		code, _, _ := strings.Cut(line, `\*`)
		for _, word := range strings.Fields(code) {
			if isProperty, isKeyword := tlaCfgKeywords[word]; isKeyword {
				collecting = isProperty
				continue
			}
			if collecting {
				props = append(props, word)
			}
		}
	}
	return props
}

// requireSeenFailing rejects a property that no config shows failing.
func requireSeenFailing(checks []tlaCheck) error {
	seen := map[string]bool{"TypeOK": true}
	for _, check := range checks {
		if check.kind == "broken" || check.kind == "finding" {
			seen[check.arg] = true
		}
	}
	for _, check := range checks {
		if check.kind != "pass" {
			continue
		}
		for _, prop := range check.properties {
			if !seen[prop] {
				return fmt.Errorf("%s checks %s, but no broken or finding config shows it failing", check.cfg, prop)
			}
		}
	}
	return nil
}

func runTLC(ctx context.Context, tool tlcTool, model tlaModel, check tlaCheck) (string, int, error) {
	work, err := os.MkdirTemp("", "alt-tla-")
	if err != nil {
		return "", 1, err
	}
	defer func() { _ = os.RemoveAll(work) }()
	args := append([]string{tool.java}, canary.TLCArgs(tool.jar, work, check.cfg, check.module)...)
	out, errOut, code, err := capture(ctx, model.dir, nil, args...)
	return out + errOut, code, err
}

func runTlaCheck(ctx context.Context, root string, tool tlcTool, model tlaModel, check tlaCheck, stdout, stderr io.Writer) error {
	out, code, err := runTLC(ctx, tool, model, check)
	if err != nil {
		return err
	}
	if check.kind == "vectors" {
		want, err := tlaVectors(model, out, code)
		if err != nil {
			return err
		}
		return diffTlaVectors(ctx, root, check.arg, want, stdout, stderr)
	}
	got := tlcOutcome(check, out, code)
	want := "pass"
	if check.kind != "pass" {
		want = check.arg + " is violated"
	}
	if got == want {
		return nil
	}
	fmt.Fprintln(stdout, out)
	return fmt.Errorf("expected %q, got %q: %s", want, got, check.about)
}

func tlcOutcome(check tlaCheck, out string, code int) string {
	switch {
	case code == 0 && strings.Contains(out, "No error has been found."):
		return "pass"
	case code == canary.TLCSafetyViolation && tlaInvariantRE.MatchString(out):
		return tlaInvariantRE.FindStringSubmatch(out)[1] + " is violated"
	case code == canary.TLCLivenessViolation && check.kind != "pass":
		return check.arg + " is violated"
	case code == canary.TLCLivenessViolation:
		return "a temporal property is violated"
	default:
		return fmt.Sprintf("TLC did not finish (exit %d)", code)
	}
}

func tlaVectors(model tlaModel, out string, code int) ([]byte, error) {
	if code != 0 {
		return nil, fmt.Errorf("TLC did not finish (exit %d): %s", code, strings.TrimSpace(out))
	}
	var lines []string
	for _, m := range tlaVectorRE.FindAllStringSubmatch(out, -1) {
		lines = append(lines, m[1])
	}
	if len(lines) == 0 {
		return nil, errors.New("the model printed no vector")
	}
	slices.Sort(lines)
	var b bytes.Buffer
	fmt.Fprintf(&b, "# Code generated by tlc %s from specs/tla/%s; DO NOT EDIT.\n", tlcVersion, model.name)
	for _, line := range slices.Compact(lines) {
		b.WriteString(line + "\n")
	}
	return b.Bytes(), nil
}

func diffTlaVectors(ctx context.Context, root, rel string, want []byte, stdout, stderr io.Writer) error {
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := ensureWithinRepo(root, path); err != nil {
		return fmt.Errorf("%s: regenerate with `make tla-vectors`: %w", rel, err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if bytes.Equal(got, want) {
		return nil
	}
	writeUnifiedDiff(ctx, root, rel, got, want, stdout, stderr)
	return fmt.Errorf("%s no longer matches the model; regenerate with `make tla-vectors`", rel)
}

func writeTlaVectors(ctx context.Context, root string, tool tlcTool, models []tlaModel, stdout, stderr io.Writer) int {
	for _, model := range models {
		for _, check := range model.checks {
			if check.kind != "vectors" {
				continue
			}
			if err := writeTlaVectorFile(ctx, root, tool, model, check); err != nil {
				fmt.Fprintf(stderr, "error: [tla/%s/%s] %s\n", model.name, check.cfg, err.Error())
				return 1
			}
			fmt.Fprintf(stdout, "Regenerated %s from specs/tla/%s/%s\n", check.arg, model.name, check.cfg)
		}
	}
	return 0
}

func writeTlaVectorFile(ctx context.Context, root string, tool tlcTool, model tlaModel, check tlaCheck) error {
	out, code, err := runTLC(ctx, tool, model, check)
	if err != nil {
		return err
	}
	want, err := tlaVectors(model, out, code)
	if err != nil {
		return err
	}
	path := filepath.Join(root, filepath.FromSlash(check.arg))
	if err := os.MkdirAll(filepath.Dir(path), fsperm.Dir); err != nil {
		return err
	}
	if err := ensureWithinRepo(root, filepath.Dir(path)); err != nil {
		return err
	}
	return os.WriteFile(path, want, fsperm.File)
}

func runTlaConformance(ctx context.Context, root, dir string) error {
	out, errOut, code, err := capture(ctx, filepath.Join(root, filepath.FromSlash(dir)), nil,
		"go", "test", "-count=1", "-run", "^TestModelConformance", ".")
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("the code and the model disagree\n%s", strings.TrimSpace(out+errOut))
	}
	if strings.Contains(out, "no tests to run") || strings.Contains(out, "no test files") {
		return errors.New("no TestModelConformance test found")
	}
	return nil
}
