package migrate

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/alt-project/altctl/internal/fsperm"
)

func TestPostgresBackuper_BackupRejectsTarType(t *testing.T) {
	pg := NewPostgresBackuper("alt", "", slog.Default(), true)
	spec := VolumeSpec{
		Name:       "meili_data",
		BackupType: BackupTypeTar,
	}

	err := pg.Backup(context.Background(), spec, "/tmp/test.dump")
	if err == nil {
		t.Error("expected error for non-PostgreSQL volume")
	}
}

func TestPostgresBackuper_RestoreRejectsTarType(t *testing.T) {
	pg := NewPostgresBackuper("alt", "", slog.Default(), true)
	spec := VolumeSpec{
		Name:       "meili_data",
		BackupType: BackupTypeTar,
	}

	err := pg.Restore(context.Background(), spec, "/tmp/test.dump")
	if err == nil {
		t.Error("expected error for non-PostgreSQL volume")
	}
}

func TestPostgresBackuper_BackupDryRun(t *testing.T) {
	pg := NewPostgresBackuper("alt", "", slog.Default(), true)
	spec := VolumeSpec{
		Name:       "db_data_17",
		Service:    "db",
		BackupType: BackupTypePostgreSQL,
		DBName:     "alt",
		DBUser:     "alt_db_user",
		DBPort:     5432,
	}

	outputPath := filepath.Join(t.TempDir(), "test.dump")
	err := pg.Backup(context.Background(), spec, outputPath)
	if err != nil {
		t.Errorf("dry-run backup should not fail: %v", err)
	}

	// File should not be created in dry-run
	if _, err := os.Stat(outputPath); err == nil {
		t.Error("file should not be created in dry-run mode")
	}
}

func TestPostgresBackuper_RestoreDryRun(t *testing.T) {
	pg := NewPostgresBackuper("alt", "", slog.Default(), true)
	spec := VolumeSpec{
		Name:       "db_data_17",
		Service:    "db",
		BackupType: BackupTypePostgreSQL,
		DBName:     "alt",
		DBUser:     "alt_db_user",
		DBPort:     5432,
	}

	// Create a dummy file to restore from
	inputPath := filepath.Join(t.TempDir(), "test.dump")
	if err := os.WriteFile(inputPath, []byte("test"), fsperm.SecretFile); err != nil {
		t.Fatal(err)
	}

	err := pg.Restore(context.Background(), spec, inputPath)
	if err != nil {
		t.Errorf("dry-run restore should not fail: %v", err)
	}
}

func TestPostgresBackuper_RestoreFileNotFound(t *testing.T) {
	pg := NewPostgresBackuper("alt", "", slog.Default(), false)
	spec := VolumeSpec{
		Name:       "db_data_17",
		Service:    "db",
		BackupType: BackupTypePostgreSQL,
		DBName:     "alt",
		DBUser:     "alt_db_user",
		DBPort:     5432,
	}

	err := pg.Restore(context.Background(), spec, "/nonexistent/test.dump")
	if err == nil {
		t.Error("expected error for missing input file")
	}
}

func TestPostgresBackuper_ContainerName(t *testing.T) {
	pg := NewPostgresBackuper("alt", "", slog.Default(), true)

	tests := []struct {
		spec VolumeSpec
		want string
	}{
		{
			VolumeSpec{Name: "db_data_17", Service: "db"},
			"alt-db",
		},
		{
			VolumeSpec{Name: "kratos_db_data", Service: "kratos-db"},
			"alt-kratos-db-1",
		},
		{
			VolumeSpec{Name: "recap_db_data", Service: "recap-db"},
			"recap-db",
		},
		{
			VolumeSpec{Name: "rag_db_data", Service: "rag-db"},
			"rag-db",
		},
		{
			VolumeSpec{Name: "knowledge-sovereign-db-data", Service: "knowledge-sovereign-db"},
			"alt-knowledge-sovereign-db-1",
		},
		{
			VolumeSpec{Name: "pre_processor_db_data", Service: "pre-processor-db"},
			"pre-processor-db",
		},
		{
			// compose/acolyte.yaml sets container_name: acolyte-db explicitly.
			VolumeSpec{Name: "acolyte_db_data", Service: "acolyte-db"},
			"acolyte-db",
		},
	}

	for _, tt := range tests {
		t.Run(tt.spec.Name, func(t *testing.T) {
			got := pg.containerName(tt.spec)
			if got != tt.want {
				t.Errorf("containerName(%s) = %q, want %q", tt.spec.Name, got, tt.want)
			}
		})
	}
}

// TestPostgresBackuper_ContainerName_UsesConfiguredProjectName guards
// against the kratos-db / knowledge-sovereign-db fallback names hardcoding
// the "alt-" project prefix: a backup run against a differently-named
// Compose project (COMPOSE_PROJECT_NAME / --project-name) would target the
// wrong (nonexistent) container for these two services when the live
// container ID can't be resolved (composeDir == "" here, forcing the
// static fallback).
func TestPostgresBackuper_ContainerName_UsesConfiguredProjectName(t *testing.T) {
	pg := NewPostgresBackuper("myproj", "", slog.Default(), true)

	tests := []struct {
		spec VolumeSpec
		want string
	}{
		{
			VolumeSpec{Name: "kratos_db_data", Service: "kratos-db"},
			"myproj-kratos-db-1",
		},
		{
			VolumeSpec{Name: "knowledge-sovereign-db-data", Service: "knowledge-sovereign-db"},
			"myproj-knowledge-sovereign-db-1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.spec.Name, func(t *testing.T) {
			got := pg.containerName(tt.spec)
			if got != tt.want {
				t.Errorf("containerName(%s) with projectName=%q = %q, want %q", tt.spec.Name, "myproj", got, tt.want)
			}
		})
	}
}

func TestPostgresBackuper_DumpFilename(t *testing.T) {
	pg := NewPostgresBackuper("alt", "", slog.Default(), true)
	spec := VolumeSpec{Name: "db_data_17", DBName: "alt"}

	got := pg.dumpFilename(spec)
	if got != "db_data_17.dump" {
		t.Errorf("dumpFilename() = %q, want %q", got, "db_data_17.dump")
	}
}

func TestRegistryPostgreSQLVolumes(t *testing.T) {
	r := NewVolumeRegistry()
	pgVolumes := r.PostgreSQL()

	if len(pgVolumes) != 7 {
		t.Errorf("Expected 7 PostgreSQL volumes, got %d", len(pgVolumes))
	}

	expectedPG := map[string]bool{
		"db_data_17":                  true,
		"kratos_db_data":              true,
		"recap_db_data":               true,
		"rag_db_data":                 true,
		"knowledge-sovereign-db-data": true,
		"pre_processor_db_data":       true,
		"acolyte_db_data":             true,
	}

	for _, v := range pgVolumes {
		if v.BackupType != BackupTypePostgreSQL {
			t.Errorf("Volume %s should be PostgreSQL type, got %s", v.Name, v.BackupType)
		}
		if !expectedPG[v.Name] {
			t.Errorf("Unexpected PostgreSQL volume: %s", v.Name)
		}
		if v.DBName == "" {
			t.Errorf("PostgreSQL volume %s should have DBName set", v.Name)
		}
		if v.DBUser == "" {
			t.Errorf("PostgreSQL volume %s should have DBUser set", v.Name)
		}
	}
}

func TestRegistryTarVolumesAfterPGChange(t *testing.T) {
	r := NewVolumeRegistry()
	tarVolumes := r.Tar()

	// 15 total - 7 PG = 8 tar
	if len(tarVolumes) != 8 {
		t.Errorf("Expected 8 tar volumes, got %d", len(tarVolumes))
	}

	// PG volumes should NOT be in tar list
	for _, v := range tarVolumes {
		if v.BackupType != BackupTypeTar {
			t.Errorf("Tar list contains non-tar volume: %s (%s)", v.Name, v.BackupType)
		}
	}
}

func TestPostgresBackuper_Backup_Permissions0700And0600(t *testing.T) {
	binDir := t.TempDir()
	fakeDocker := filepath.Join(binDir, "docker")
	script := "#!/usr/bin/env sh\nprintf 'PGDMP-fake-content'\n"
	// #nosec G306 -- executable fake docker script for test PATH
	if err := os.WriteFile(fakeDocker, []byte(script), fsperm.OwnerExecFile); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	pg := NewPostgresBackuper("alt", "", slog.Default(), false)
	spec := VolumeSpec{
		Name:       "db_data_17",
		Service:    "db",
		BackupType: BackupTypePostgreSQL,
		DBName:     "alt",
		DBUser:     "alt_db_user",
		DBPort:     5432,
	}

	outDir := filepath.Join(t.TempDir(), "pg_out")
	outputPath := filepath.Join(outDir, "db_data_17.dump")
	if err := pg.Backup(context.Background(), spec, outputPath); err != nil {
		t.Fatalf("Backup failed: %v", err)
	}

	dirInfo, err := os.Stat(outDir)
	if err != nil {
		t.Fatal(err)
	}
	if got := dirInfo.Mode().Perm(); got != 0o700 {
		t.Errorf("output directory mode = %#o, want 0700", got)
	}

	fileInfo, err := os.Stat(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := fileInfo.Mode().Perm(); got != 0o600 {
		t.Errorf("output dump file mode = %#o, want 0600", got)
	}
}

func TestVolumeBackuper_Backup_Permissions0700And0600(t *testing.T) {
	binDir := t.TempDir()
	fakeDocker := filepath.Join(binDir, "docker")
	// Fake docker script:
	// - "volume inspect ..." -> exit 0
	// - "run --rm -v <vol>:/data:ro -v <hostdir>:/backup busybox tar czvf /backup/<file> ..." -> creates <hostdir>/<file> with 0644
	script := `#!/usr/bin/env sh
set -e
if [ "$1" = "volume" ]; then
  exit 0
fi
if [ "$1" = "run" ]; then
  # arg 6 is "<hostdir>:/backup", arg 10 is "/backup/<file>"
  hostdir="${6%:/backup}"
  file="${10#/backup/}"
  umask 0022
  printf 'fake-tar-gz' > "${hostdir}/${file}"
  chmod 0644 "${hostdir}/${file}"
  exit 0
fi
exit 1
`
	// #nosec G306 -- executable fake docker script for test PATH
	if err := os.WriteFile(fakeDocker, []byte(script), fsperm.OwnerExecFile); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	vb := NewVolumeBackuper("alt", slog.Default(), false)
	spec := VolumeSpec{
		Name:       "meili_data",
		Service:    "meilisearch",
		BackupType: BackupTypeTar,
	}

	outDir := filepath.Join(t.TempDir(), "vol_out")
	outputPath := filepath.Join(outDir, "meili_data.tar.gz")
	if err := vb.Backup(context.Background(), spec, outputPath); err != nil {
		t.Fatalf("VolumeBackuper.Backup failed: %v", err)
	}

	dirInfo, err := os.Stat(outDir)
	if err != nil {
		t.Fatal(err)
	}
	if got := dirInfo.Mode().Perm(); got != 0o700 {
		t.Errorf("volume output directory mode = %#o, want 0700", got)
	}

	fileInfo, err := os.Stat(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := fileInfo.Mode().Perm(); got != 0o600 {
		t.Errorf("volume archive file mode = %#o, want 0600", got)
	}
}
