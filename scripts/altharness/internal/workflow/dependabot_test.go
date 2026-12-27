package workflow

import (
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDependabotWatchesEveryGoModuleAndDockerfile(t *testing.T) {
	root := repoRoot(t)
	text, err := os.ReadFile(filepath.Join(root, ".github", "dependabot.yml"))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := parseYAML(string(text))
	if err != nil {
		t.Fatal(err)
	}
	updates, _ := doc.(ymap).get("updates")
	watched := map[any][]any{}
	for _, update := range updates.([]any) {
		ecosystem, _ := update.(ymap).get("package-ecosystem")
		if dirs, ok := update.(ymap).get("directories"); ok {
			watched[ecosystem] = dirs.([]any)
		}
	}

	out, err := exec.Command("git", "-C", root, "ls-files", "-z", "*go.mod", "*Dockerfile*").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range strings.Split(strings.TrimRight(string(out), "\x00"), "\x00") {
		dir, name := path.Split(file)
		ecosystem := "docker"
		switch {
		case name == "go.mod":
			ecosystem = "gomod"
			module, err := os.ReadFile(filepath.Join(root, file))
			if err != nil {
				t.Fatal(err)
			}
			// Generated code takes its versions from the service around it.
			if !strings.Contains(string(module), "require") || strings.HasSuffix(dir, "/internal/gen/proto/") {
				continue
			}
		case !strings.HasPrefix(name, "Dockerfile") || strings.HasSuffix(name, ".dockerignore"):
			continue
		}
		if !slices.Contains(watched[ecosystem], any("/"+path.Clean(dir))) {
			t.Errorf("%s: %s is missing from the %q directories in .github/dependabot.yml", file, path.Clean(dir), ecosystem)
		}
	}
}
