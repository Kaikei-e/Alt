package migrate

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// excludedDBVolumes lists *_db_data / *-db-data volumes found in
// compose/*.yaml that are intentionally NOT registered in defaultVolumes,
// with the reason why. Every db-shaped volume must appear either in
// NewVolumeRegistry() or here -- see TestVolumeUniverse_EveryDBVolumeIsRegisteredOrExcluded.
// This is the guard the acolyte_db_data bug (silently unprotected by
// `altctl migrate backup --profile all`) should have caught.
var excludedDBVolumes = map[string]string{
	"dev_db_data":  "compose/dev.yaml is a local dev-only overlay stack (ephemeral, disposable by design); not part of any backup profile",
	"pact_db_data": "compose/pact.yaml is CI-only (Pact Broker for contract testing); ephemeral, not backed up",
}

// composeVolumesDoc decodes only the top-level "volumes:" key of a compose
// YAML document as a raw yaml.Node, mirroring internal/stack's
// composeFileDoc technique (services:) and internal/setup's
// composeSecretsDoc technique (secrets:) -- we only need the mapping's
// keys, not full anchor/alias resolution.
type composeVolumesDoc struct {
	Volumes yaml.Node `yaml:"volumes"`
}

// composeFileVolumeNames reads a compose YAML file and returns the keys of
// its top-level volumes: mapping.
func composeFileVolumeNames(t *testing.T, dir, name string) ([]string, error) {
	t.Helper()
	data := readFileIn(t, dir, name)
	var doc composeVolumesDoc
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if doc.Volumes.Kind != yaml.MappingNode {
		return nil, nil
	}
	var names []string
	for i := 0; i+1 < len(doc.Volumes.Content); i += 2 {
		key := doc.Volumes.Content[i]
		if key.Kind == yaml.ScalarNode {
			names = append(names, key.Value)
		}
	}
	return names, nil
}

// repoComposeDir resolves compose/ from this test file's own location
// (runtime.Caller), independent of `go test`'s working directory.
func repoComposeDir(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	// this file: <repo>/altctl/internal/migrate/registry_sync_test.go
	repoRoot := filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(thisFile))))
	dir := filepath.Join(repoRoot, "compose")
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Fatalf("resolved compose dir does not exist at %s: %v", dir, err)
	}
	return dir
}

// isDBVolumeName reports whether a volume name looks like a PostgreSQL
// database volume by the *_db_data / *-db-data naming convention every
// database volume in this repo follows (db_data_17, kratos_db_data,
// acolyte_db_data, knowledge-sovereign-db-data, ...).
func isDBVolumeName(name string) bool {
	return strings.Contains(name, "db_data") || strings.Contains(name, "db-data")
}

// TestVolumeUniverse_EveryDBVolumeIsRegisteredOrExcluded derives the full
// volume-name universe from every compose/*.yaml's top-level volumes:
// block and asserts each *_db_data / *-db-data volume is either registered
// in NewVolumeRegistry() (so `altctl migrate backup` protects it) or
// explicitly listed in excludedDBVolumes with a reason. This is the sync
// test that would have caught acolyte_db_data being silently unprotected:
// the next new database can no longer land in compose/*.yaml without this
// test forcing a decision (register it, or document why not).
func TestVolumeUniverse_EveryDBVolumeIsRegisteredOrExcluded(t *testing.T) {
	dir := repoComposeDir(t)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("reading compose dir: %v", err)
	}

	seen := make(map[string]bool)
	var dbVolumes []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".yaml") && !strings.HasSuffix(name, ".yml") {
			continue
		}
		names, err := composeFileVolumeNames(t, dir, name)
		if err != nil {
			t.Fatalf("parsing %s: %v", name, err)
		}
		for _, vn := range names {
			if !isDBVolumeName(vn) || seen[vn] {
				continue
			}
			seen[vn] = true
			dbVolumes = append(dbVolumes, vn)
		}
	}

	if len(dbVolumes) == 0 {
		t.Fatal("found zero *_db_data volumes across compose/*.yaml -- the scan is almost certainly broken")
	}
	sort.Strings(dbVolumes)

	r := NewVolumeRegistry()

	for _, name := range dbVolumes {
		if _, ok := r.Get(name); ok {
			continue
		}
		if reason, ok := excludedDBVolumes[name]; ok && reason != "" {
			continue
		}
		t.Errorf("volume %q (from compose/*.yaml) is neither registered in NewVolumeRegistry() nor listed in excludedDBVolumes with a reason -- "+
			"altctl migrate backup would silently skip its data. Register it, or add an excludedDBVolumes entry explaining why not.", name)
	}
}

// TestExcludedDBVolumes_StillReferencedByCompose keeps excludedDBVolumes
// itself from drifting: an excluded entry that no longer exists anywhere
// in compose/*.yaml (stack removed) is stale and should be deleted so the
// exclusion list doesn't accumulate cruft that masks future mistakes.
func TestExcludedDBVolumes_StillReferencedByCompose(t *testing.T) {
	dir := repoComposeDir(t)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("reading compose dir: %v", err)
	}

	found := make(map[string]bool)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".yaml") && !strings.HasSuffix(name, ".yml") {
			continue
		}
		names, err := composeFileVolumeNames(t, dir, name)
		if err != nil {
			t.Fatalf("parsing %s: %v", name, err)
		}
		for _, vn := range names {
			found[vn] = true
		}
	}

	for name := range excludedDBVolumes {
		if !found[name] {
			t.Errorf("excludedDBVolumes[%q] is stale: no compose/*.yaml volumes: block declares it anymore", name)
		}
	}
}

// composeServiceVolumes returns the named volumes each compose service mounts,
// leaving out backup.yaml: it mounts volumes to copy them, not to use them.
func composeServiceVolumes(t *testing.T) map[string]bool {
	t.Helper()
	dir := repoComposeDir(t)
	files, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("listing compose files in %s: %v (%d found)", dir, err, len(files))
	}

	mounted := make(map[string]bool)
	for _, file := range files {
		if filepath.Base(file) == "backup.yaml" {
			continue
		}
		var doc struct {
			Services map[string]struct {
				Volumes []yaml.Node `yaml:"volumes"`
			} `yaml:"services"`
		}
		if err := yaml.Unmarshal(readFileIn(t, dir, filepath.Base(file)), &doc); err != nil {
			t.Fatalf("parsing %s: %v", file, err)
		}
		for _, svc := range doc.Services {
			for _, v := range svc.Volumes {
				if v.Kind == yaml.ScalarNode {
					source, _, _ := strings.Cut(v.Value, ":")
					mounted[source] = true
					continue
				}
				var long struct {
					Type   string `yaml:"type"`
					Source string `yaml:"source"`
				}
				if err := v.Decode(&long); err != nil {
					t.Fatalf("parsing a volume of %s: %v", file, err)
				}
				if long.Type == "volume" {
					mounted[long.Source] = true
				}
			}
		}
	}
	return mounted
}

// A volume no service mounts is never created, so backing it up always fails.
func TestRegisteredVolumes_AreMountedByAService(t *testing.T) {
	mounted := composeServiceVolumes(t)
	for _, spec := range NewVolumeRegistry().All() {
		if !mounted[spec.Name] {
			t.Errorf("volume %q is registered for backup but no compose service mounts it", spec.Name)
		}
	}
}

// Losing the CA means re-registering and restarting every mTLS service.
func TestEssentialProfile_IncludesInternalCA(t *testing.T) {
	volumes, err := ResolveVolumes(NewVolumeRegistry(), ProfileEssential, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range volumes {
		if spec.Name == "step_ca_data" {
			if spec.Service != "step-ca" || spec.BackupType != BackupTypeTar {
				t.Errorf("step_ca_data spec = %+v, want service step-ca backed up with tar", spec)
			}
			return
		}
	}
	t.Error("the essential profile does not back up step_ca_data")
}
