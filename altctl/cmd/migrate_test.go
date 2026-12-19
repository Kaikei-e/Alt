package cmd

import (
	"fmt"
	"strings"
	"testing"

	"github.com/alt-project/altctl/internal/migrate"
)

func TestMigrateHelp_ListsAllRegisteredPostgreSQLDatabases(t *testing.T) {
	r := migrate.NewVolumeRegistry()

	for _, spec := range r.PostgreSQL() {
		if !strings.Contains(migrateCmd.Long, spec.Name) {
			t.Errorf("migrateCmd.Long omits registered PostgreSQL volume %q", spec.Name)
		}
		if !strings.Contains(migrateSnapshotCmd.Long, spec.Name) {
			t.Errorf("migrateSnapshotCmd.Long omits registered PostgreSQL volume %q", spec.Name)
		}
	}

	profileCounts := []struct {
		profile migrate.BackupProfile
		label   string
	}{
		{migrate.ProfileDB, "db"},
		{migrate.ProfileEssential, "essential"},
		{migrate.ProfileAll, "all"},
	}
	for _, tc := range profileCounts {
		vols, err := migrate.ResolveVolumes(r, tc.profile, nil, nil)
		if err != nil {
			t.Fatalf("ResolveVolumes(%s): %v", tc.profile, err)
		}
		want := fmt.Sprintf("%d volumes", len(vols))
		if !strings.Contains(migrateCmd.Long, want) {
			t.Errorf("migrateCmd.Long missing accurate count %q for profile %s", want, tc.label)
		}
	}
}
