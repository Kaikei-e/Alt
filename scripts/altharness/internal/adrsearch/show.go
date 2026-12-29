package adrsearch

import (
	"context"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
)

const (
	showUsageLine = "usage: alt-harness adr-show [-n] <id>..."
	showHint      = "# For part of this text, pipe adr-show -n (adds the file's line numbers) into grep. To search every ADR, run adr-search '<pattern>' (-l <id> lists the ADRs that mention it)."
)

var adrRefRE = regexp.MustCompile(`^(?:\[\[)?(?:.*/)?(?:(?i:ADR)-)?(\d{1,6})(?:\.md)?(?:\]\])?$`)

// RunShow executes `alt-harness adr-show`: the full text of each ADR under a line that says whether it is still in force.
func RunShow(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		_, _ = fmt.Fprintln(stdout, showUsageLine)
		return 0
	}
	numbered := len(args) > 0 && args[0] == "-n"
	if numbered {
		args = args[1:]
	}
	ids, err := parseADRRefs(args)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "alt-harness adr-show: %v\n%s\n", err, showUsageLine)
		return 2
	}
	c, err := loadCorpus(ctx)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "alt-harness adr-show: %v\n", err)
		return 2
	}

	code := 0
	separator := showHint + "\n"
	for _, id := range ids {
		node, ok := c.nodesByID[id]
		if !ok {
			_, _ = fmt.Fprintf(stderr, "alt-harness adr-show: no ADR %s in %s\n", id, c.root)
			code = 1
			continue
		}
		raw, err := os.ReadFile(c.path(node))
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "alt-harness adr-show: cannot read %s: %v\n", node.Path, err)
			return 2
		}
		body := string(raw)
		if !strings.HasSuffix(body, "\n") {
			body += "\n"
		}
		_, _ = fmt.Fprintf(stdout, "%s# %s (%s)\n\n", separator, c.header(node), node.Path)
		if numbered {
			for i, line := range strings.SplitAfter(strings.TrimSuffix(body, "\n"), "\n") {
				_, _ = fmt.Fprintf(stdout, "%d:%s", i+1, line)
			}
			_, _ = fmt.Fprintln(stdout)
		} else {
			_, _ = io.WriteString(stdout, body)
		}
		separator = "\n"
	}
	return code
}

func parseADRRefs(args []string) ([]string, error) {
	if len(args) == 0 {
		return nil, fmt.Errorf("expected at least 1 ADR id")
	}
	ids := make([]string, 0, len(args))
	for _, arg := range args {
		m := adrRefRE.FindStringSubmatch(arg)
		if m == nil {
			return nil, fmt.Errorf("not an ADR id: %q", arg)
		}
		ids = append(ids, strings.Repeat("0", 6-len(m[1]))+m[1])
	}
	return ids, nil
}
