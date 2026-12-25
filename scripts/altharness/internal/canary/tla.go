package canary

import (
	"alt/scripts/altharness/internal/fsperm"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Exit codes of tlc2.TLC.
const (
	TLCSafetyViolation   = 12
	TLCLivenessViolation = 13
)

const tlaCanaryModule = `---- MODULE Canary ----
EXTENDS Naturals
VARIABLE n
Init == n = 0
Next == n' = (n + 1) % 3
Spec == Init /\ [][Next]_n /\ WF_n(Next)
Small == n < 2
Rests == <>[](n = 0)
====
`

type tlaCanaryConfig struct {
	jar     string
	javaBin string
	workDir string
}

// TLCArgs fixes the worker count and the fingerprint, so one model always gives one counterexample.
func TLCArgs(jar, workDir, cfg, module string) []string {
	return []string{
		"-XX:+UseParallelGC", "-Xmx2g", "-Djava.io.tmpdir=" + workDir,
		"-cp", jar, "tlc2.TLC",
		"-metadir", filepath.Join(workDir, "states"), "-workers", "1", "-fp", "0",
		"-config", cfg, module + ".tla",
	}
}

func runTlaCanary(ctx context.Context, st streams, cfg tlaCanaryConfig) int {
	return withWorkDir(st, cfg.workDir, "alt-tla-canary-", "tla", func(dir string) int {
		if err := os.WriteFile(filepath.Join(dir, "Canary.tla"), []byte(tlaCanaryModule), fsperm.File); err != nil {
			st.error("ERROR: CANARY AUDIT FAILED (tla): " + err.Error())
			return exitFail
		}
		for _, c := range []struct {
			name, property string
			code           int
		}{
			{"canary-safety", "INVARIANT Small", TLCSafetyViolation},
			{"canary-liveness", "PROPERTY Rests", TLCLivenessViolation},
		} {
			body := "SPECIFICATION Spec\n" + c.property + "\n"
			if err := os.WriteFile(filepath.Join(dir, c.name+".cfg"), []byte(body), fsperm.File); err != nil {
				st.error("ERROR: CANARY AUDIT FAILED (tla): " + err.Error())
				return exitFail
			}
			res := runCmd(ctx, 0, cfg.javaBin, TLCArgs(cfg.jar, dir, c.name+".cfg", "Canary"), dir, nil)
			if res.err != nil || res.code != c.code || !strings.Contains(res.combined(), "violated") {
				st.error(fmt.Sprintf("ERROR: CANARY AUDIT FAILED (tla/%s): expected TLC to report a violation (exit %d), got exit %d (output: %s)",
					c.name, c.code, res.code, snippet(res.combined())))
				return exitFail
			}
		}
		st.info("canary audit passed (tla): safety violation (exit 12), liveness violation (exit 13)")
		return exitOK
	})
}
