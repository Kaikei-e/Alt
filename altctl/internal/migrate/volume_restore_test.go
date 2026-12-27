package migrate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alt-project/altctl/internal/fsperm"
)

// restoreDockerScript stands in for docker: it runs the container's command
// on the host, with /data and /backup replaced by the test's directories.
const restoreDockerScript = `#!/usr/bin/env bash
set -u
if [ "$1" = volume ]; then exit 0; fi
shift
backup=
while [ $# -gt 0 ]; do
	case $1 in
	--rm) shift ;;
	-v)
		case $2 in
		*:/backup:ro) backup=${2%:/backup:ro} ;;
		esac
		shift 2
		;;
	*) break ;;
	esac
done
shift
args=()
for a in "$@"; do
	a=${a//\/data/$FAKE_VOLUME}
	args+=("${a//\/backup/$backup}")
done
export PATH="$FAKE_TOOLS:$PATH"
exec ${FAKE_SHELL:-} "${args[@]}"
`

// failingMvScript fails or kills the calling shell on the FAKE_MV_AT-th call.
const failingMvScript = `#!/usr/bin/env bash
n=$(($(cat "$FAKE_MV_COUNT" 2>/dev/null || echo 0) + 1))
echo "$n" >"$FAKE_MV_COUNT"
if [ "$n" = "$FAKE_MV_AT" ]; then
	if [ "$FAKE_MV_MODE" = crash ]; then kill -9 "$PPID"; fi
	echo "mv: simulated failure" >&2
	exit 1
fi
exec "$REAL_MV" "$@"
`

// withEachToolset runs a test with the host's tools and with those of busybox,
// which is what the container has.
func withEachToolset(t *testing.T, test func(t *testing.T)) {
	t.Helper()
	t.Run("host", test)
	t.Run("busybox", func(t *testing.T) {
		if _, err := exec.LookPath("busybox"); err != nil {
			t.Skip("busybox not installed")
		}
		t.Setenv("FAKE_SHELL", "busybox")
		test(t)
	})
}

var restoreSpec = VolumeSpec{Name: "meili_data", BackupType: BackupTypeTar}

type restoreSandbox struct {
	volume  string
	archive string
	mvCount string
}

// newRestoreSandbox prepares a volume directory holding `current` and an
// archive path, and puts the fake docker on PATH.
func newRestoreSandbox(t *testing.T, current map[string]string) *restoreSandbox {
	t.Helper()
	base := t.TempDir()
	s := &restoreSandbox{
		volume:  filepath.Join(base, "vol"),
		archive: filepath.Join(base, "archives", "meili_data.tar.gz"),
		mvCount: filepath.Join(base, "mv-count"),
	}
	tools := filepath.Join(base, "tools")
	for _, dir := range []string{s.volume, filepath.Dir(s.archive), tools} {
		require.NoError(t, os.MkdirAll(dir, fsperm.SecretDir))
	}
	for name, content := range current {
		path := filepath.Join(s.volume, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), fsperm.SecretDir))
		require.NoError(t, os.WriteFile(path, []byte(content), fsperm.SecretFile))
	}

	writeFakeDocker(t, restoreDockerScript)
	realMv, err := exec.LookPath("mv")
	require.NoError(t, err)
	// #nosec G306 -- executable test double on the sandbox PATH
	require.NoError(t, os.WriteFile(filepath.Join(tools, "mv"), []byte(failingMvScript), fsperm.OwnerExecFile))
	t.Setenv("REAL_MV", realMv)
	t.Setenv("FAKE_TOOLS", tools)
	t.Setenv("FAKE_VOLUME", s.volume)
	t.Setenv("FAKE_MV_COUNT", s.mvCount)
	t.Setenv("FAKE_MV_AT", "0")
	t.Setenv("FAKE_MV_MODE", "fail")
	return s
}

// breakMvAt makes the n-th rename of the next restore fail or crash.
func (s *restoreSandbox) breakMvAt(t *testing.T, n int, mode string) {
	t.Helper()
	require.NoError(t, os.WriteFile(s.mvCount, []byte("0"), fsperm.SecretFile))
	t.Setenv("FAKE_MV_AT", strconv.Itoa(n))
	t.Setenv("FAKE_MV_MODE", mode)
}

func (s *restoreSandbox) mvCalls(t *testing.T) int {
	t.Helper()
	n, err := strconv.Atoi(strings.TrimSpace(string(readFileIn(t, filepath.Dir(s.mvCount), filepath.Base(s.mvCount)))))
	require.NoError(t, err)
	return n
}

func (s *restoreSandbox) restore() error {
	return NewVolumeBackuper("alt", slog.New(slog.DiscardHandler), false).Restore(context.Background(), restoreSpec, s.archive)
}

// contents returns every regular file and symlink in the volume by path.
func (s *restoreSandbox) contents(t *testing.T) map[string]string {
	t.Helper()
	got := map[string]string{}
	require.NoError(t, filepath.WalkDir(s.volume, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(s.volume, path)
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			got[rel] = "-> " + target
			return err
		}
		got[rel] = string(readFileIn(t, filepath.Dir(path), filepath.Base(path)))
		return nil
	}))
	return got
}

func (s *restoreSandbox) requireNoWorkFiles(t *testing.T) {
	t.Helper()
	entries, err := os.ReadDir(s.volume)
	require.NoError(t, err)
	for _, e := range entries {
		require.NotContains(t, e.Name(), ".altctl-restore", "a work directory was left in the volume")
	}
}

// tarOf builds the archive `tar czf x -C /data .` would: a "./" entry first.
func tarOf(t *testing.T, rootMode int64, files map[string]string) []byte {
	t.Helper()
	var raw bytes.Buffer
	tw := tar.NewWriter(&raw)
	require.NoError(t, tw.WriteHeader(&tar.Header{Name: "./", Typeflag: tar.TypeDir, Mode: rootMode, Uid: os.Getuid(), Gid: os.Getgid()}))
	for name, content := range files {
		h := &tar.Header{Name: "./" + name, Typeflag: tar.TypeReg, Mode: 0o600, Size: int64(len(content)), Uid: os.Getuid(), Gid: os.Getgid()}
		require.NoError(t, tw.WriteHeader(h))
		_, err := tw.Write([]byte(content))
		require.NoError(t, err)
	}
	require.NoError(t, tw.Close())
	return raw.Bytes()
}

func gzipped(t *testing.T, raw []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	gw := gzip.NewWriter(&out)
	_, err := gw.Write(raw)
	require.NoError(t, err)
	require.NoError(t, gw.Close())
	return out.Bytes()
}

func (s *restoreSandbox) writeArchive(t *testing.T, content []byte) {
	t.Helper()
	require.NoError(t, os.WriteFile(s.archive, content, fsperm.SecretFile))
}

func currentData() map[string]string {
	return map[string]string{
		"data.ms/index":  "current index",
		"with space":     "current space",
		".hidden":        "current hidden",
		"..two-dots":     "current two dots",
		"star*[x]?":      "current glob characters",
		"shared/current": "only in the volume",
	}
}

func backupData() map[string]string {
	return map[string]string{
		"data.ms/index": "backup index",
		"shared/backup": "only in the backup",
		".hidden":       "backup hidden",
	}
}

func TestVolumeRestore_ReplacesContents(t *testing.T) {
	withEachToolset(t, replacesContents)
}

func replacesContents(t *testing.T) {
	s := newRestoreSandbox(t, currentData())
	require.NoError(t, os.Symlink("nowhere", filepath.Join(s.volume, "dangling")))
	s.writeArchive(t, gzipped(t, tarOf(t, 0o750, backupData())))

	// #nosec G302 -- a mode that neither the archive nor a new directory has
	require.NoError(t, os.Chmod(s.volume, 0o711))

	require.NoError(t, s.restore())

	require.Equal(t, backupData(), s.contents(t))
	s.requireNoWorkFiles(t)
	info, err := os.Stat(s.volume)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o711), info.Mode().Perm(), "a service that is not root must still be able to use its volume")
}

func TestVolumeRestore_BadArchiveKeepsCurrentData(t *testing.T) {
	withEachToolset(t, badArchiveKeepsCurrentData)
}

func badArchiveKeepsCurrentData(t *testing.T) {
	big := map[string]string{"first": "extracted before the damage", "second": strings.Repeat("x", 4096)}
	whole := gzipped(t, tarOf(t, 0o750, big))
	flipped := bytes.Clone(whole)
	flipped[len(flipped)-6] ^= 0xff // the gzip checksum
	rawTar := tarOf(t, 0o750, big)

	for name, content := range map[string][]byte{
		"not an archive":     []byte("this is not a gzip file"),
		"truncated gzip":     whole[:len(whole)/2],
		"truncated tar":      gzipped(t, rawTar[:len(rawTar)-3072]),
		"checksum mismatch":  flipped,
		"archive of nothing": gzipped(t, tarOf(t, 0o750, nil)),
	} {
		t.Run(name, func(t *testing.T) {
			s := newRestoreSandbox(t, currentData())
			before, err := os.Stat(s.volume)
			require.NoError(t, err)
			s.writeArchive(t, content)

			err = s.restore()

			require.Error(t, err)
			require.Equal(t, currentData(), s.contents(t), "a bad backup must not cost the current data")
			s.requireNoWorkFiles(t)
			after, statErr := os.Stat(s.volume)
			require.NoError(t, statErr)
			require.Equal(t, before.Mode(), after.Mode())
			require.Contains(t, err.Error(), "the volume was not changed", "the error must carry the cause")
		})
	}
}

func TestVolumeRestore_EmptyBackupOfEmptyVolumeSucceeds(t *testing.T) {
	withEachToolset(t, emptyBackupOfEmptyVolumeSucceeds)
}

func emptyBackupOfEmptyVolumeSucceeds(t *testing.T) {
	s := newRestoreSandbox(t, nil)
	s.writeArchive(t, gzipped(t, tarOf(t, 0o755, nil)))

	require.NoError(t, s.restore())
	require.Empty(t, s.contents(t))
	s.requireNoWorkFiles(t)
}

// A rename can fail at any point of the swap; whichever one it is, the volume
// must hold exactly what it held before.
func TestVolumeRestore_FailedSwapPutsCurrentDataBack(t *testing.T) {
	s := newRestoreSandbox(t, currentData())
	s.writeArchive(t, gzipped(t, tarOf(t, 0o750, backupData())))
	mode := func() os.FileMode {
		info, err := os.Stat(s.volume)
		require.NoError(t, err)
		return info.Mode()
	}
	before := mode()

	failures := 0
	for n := 1; n < 100; n++ {
		s.breakMvAt(t, n, "fail")
		if err := s.restore(); err == nil {
			require.Less(t, s.mvCalls(t), n, "the restore reported success although a rename failed")
			break
		}
		failures++
		require.Equal(t, currentData(), s.contents(t), "rename %d failed", n)
		require.Equal(t, before, mode(), "rename %d failed", n)
		s.requireNoWorkFiles(t)
	}

	require.Greater(t, failures, len(currentData()), "the swap must be exercised at every rename")
	require.Equal(t, backupData(), s.contents(t))
}

// The host can go down in the middle of the swap. The next restore starts by
// putting the earlier data back, so a failing second attempt still loses nothing.
func TestVolumeRestore_InterruptedSwapIsUndoneByTheNextRestore(t *testing.T) {
	good := gzipped(t, tarOf(t, 0o750, backupData()))
	crashes := 0
	for n := 1; n < 100; n++ {
		s := newRestoreSandbox(t, currentData())
		s.writeArchive(t, good)
		s.breakMvAt(t, n, "crash")
		if err := s.restore(); err == nil {
			require.Less(t, s.mvCalls(t), n)
			break
		}
		crashes++

		s.breakMvAt(t, 0, "fail")
		s.writeArchive(t, []byte("this is not a gzip file"))
		require.Error(t, s.restore())
		require.Equal(t, currentData(), s.contents(t), "crashed at rename %d", n)
		s.requireNoWorkFiles(t)

		s.writeArchive(t, good)
		require.NoError(t, s.restore())
		require.Equal(t, backupData(), s.contents(t), "crashed at rename %d", n)
	}
	require.Greater(t, crashes, len(currentData()))
}
