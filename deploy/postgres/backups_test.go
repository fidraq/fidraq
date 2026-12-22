package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestTheNightlyBackupRunsAtThreeUTC(t *testing.T) {
	riyadh := time.FixedZone("AST", 3*3600)
	cases := map[time.Time]time.Time{
		time.Date(2026, 12, 22, 2, 59, 0, 0, time.UTC): time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC):  time.Date(2026, 12, 23, 3, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC): time.Date(2026, 12, 23, 3, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC): time.Date(2027, 1, 1, 3, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 22, 5, 59, 59, 0, riyadh):  time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 22, 6, 0, 0, 0, riyadh):    time.Date(2026, 12, 23, 3, 0, 0, 0, time.UTC),
	}
	for now, want := range cases {
		require.Equal(t, want, nextNightly(now), now.String())
	}
}

func TestLatestFullBackupReadsBarmansList(t *testing.T) {
	listing := []byte(`{"backups_list": [
		{"backup_id": "20261221T030000", "status": "DONE", "end_time": "Mon Dec 21 03:00:26 2026", "end_time_iso": "2026-12-21T03:00:26.512345+00:00"},
		{"backup_id": "20261222T030000", "status": "DONE", "end_time": "Tue Dec 22 03:00:31 2026", "end_time_iso": "2026-12-22T03:00:31+00:00"},
		{"backup_id": "20261222T150000", "status": "FAILED", "end_time_iso": "2026-12-22T15:00:09+00:00"},
		{"backup_id": "20261222T160000", "status": "STARTED"}
	]}`)
	got, err := latestFullBackup(listing)
	require.NoError(t, err)
	require.Equal(t, time.Date(2026, 12, 22, 3, 0, 31, 0, time.UTC), got.UTC(), "failed and unfinished backups do not count")

	got, err = latestFullBackup([]byte(`{"backups_list": []}`))
	require.NoError(t, err)
	require.True(t, got.IsZero())

	_, err = latestFullBackup([]byte(`not json`))
	require.Error(t, err)
}

func at(t time.Time) *time.Time { return &t }

func TestProblems(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	fine := state{Enabled: true, DBName: "fidraq-db", FullBackup: now.Add(-9 * time.Hour), LocalCopy: now.Add(-9 * time.Hour),
		Archiver: archiver{LastArchived: at(now.Add(-time.Minute)), LastFailed: at(now.Add(-time.Hour))}}
	require.Empty(t, problems(fine, now))

	never := fine
	never.Archiver = archiver{}
	require.Empty(t, problems(never, now), "a database that has sent nothing and failed nothing is fine")

	kinds := func(s state) []alertKind {
		var out []alertKind
		for _, p := range problems(s, now) {
			out = append(out, p.Kind)
		}
		return out
	}
	failing := fine
	failing.Archiver = archiver{LastArchived: at(now.Add(-time.Hour)), LastFailed: at(now.Add(-time.Second))}
	require.Equal(t, []alertKind{logBackupFailing}, kinds(failing))
	failedFirst := fine
	failedFirst.Archiver = archiver{LastFailed: at(now)}
	require.Equal(t, []alertKind{logBackupFailing}, kinds(failedFirst))
	unreachable := fine
	unreachable.ArchiveErr = errors.New("connection refused")
	require.Equal(t, []alertKind{logBackupFailing}, kinds(unreachable))

	old := fine
	old.FullBackup = now.Add(-27 * time.Hour)
	old.LocalCopy = time.Time{}
	require.Equal(t, []alertKind{backupMissing, localCopyFailed}, kinds(old))

	off := old
	off.Enabled = false
	off.Archiver = failing.Archiver
	require.Equal(t, []alertKind{localCopyFailed}, kinds(off), "with backups off only the local copy is watched")
}

func TestLogBackupAlertsWaitFiveMinutesOfFailing(t *testing.T) {
	var wt watcher
	start := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	failing := []problem{{logBackupFailing, "x"}}
	require.Empty(t, wt.toRaise(failing, start))
	require.Empty(t, wt.toRaise(failing, start.Add(4*time.Minute)))
	require.Equal(t, failing, wt.toRaise(failing, start.Add(5*time.Minute)))

	require.Empty(t, wt.toRaise(nil, start.Add(6*time.Minute)), "it recovered")
	require.Empty(t, wt.toRaise(failing, start.Add(7*time.Minute)), "a new failure waits again")

	other := []problem{{backupMissing, "y"}}
	require.Equal(t, other, wt.toRaise(other, start.Add(8*time.Minute)), "other problems are raised at once")
}

func TestLocalCopiesCarryTheirDatabasesName(t *testing.T) {
	at := time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC)
	require.Equal(t, "fidraq-db-2-2026-12-22T0300Z.dump", localCopyName("fidraq-db-2", at))
	c, ok := parseLocalCopy("fidraq-db-2-2026-12-22T0300Z.dump")
	require.True(t, ok)
	require.Equal(t, "fidraq-db-2", c.dbName)
	require.Equal(t, at, c.at)
	for _, name := range []string{"fidraq-db-2026-12-22T0300Z.dump.part", "notes.txt", "-2026-12-22T0300Z.dump", "Fidraq-2026-12-22T0300Z.dump", "fidraq-db-2026-12-22.dump"} {
		_, ok := parseLocalCopy(name)
		require.False(t, ok, name)
	}
}

func TestOldLocalCopiesAreDeletedAndEachDatabaseSeesOnlyItsOwn(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	w := &worker{s: backupSettings{DBName: "fidraq-db-2"}, dir: dir, keepDays: 14, now: func() time.Time { return now }}
	ages := map[string]time.Duration{
		localCopyName("fidraq-db", now.Add(-15*24*time.Hour)):   15 * 24 * time.Hour,
		localCopyName("fidraq-db", now.Add(-7*time.Hour)):       7 * time.Hour,
		localCopyName("fidraq-db-2", now.Add(-13*24*time.Hour)): 13 * 24 * time.Hour,
		"notes.dump": 40 * 24 * time.Hour,
	}
	for name, age := range ages {
		require.NoError(t, touch(filepath.Join(dir, name), now.Add(-age)))
	}
	w.prune()
	left, err := os.ReadDir(dir)
	require.NoError(t, err)
	var names []string
	for _, e := range left {
		names = append(names, e.Name())
	}
	require.ElementsMatch(t, []string{localCopyName("fidraq-db", now.Add(-7*time.Hour)), localCopyName("fidraq-db-2", now.Add(-13*24*time.Hour)), "notes.dump"}, names, "old copies of every database go, other files stay")

	newest, err := w.newestDump()
	require.NoError(t, err)
	require.Equal(t, now.Add(-13*24*time.Hour), newest.UTC(), "the old database's fresh copy does not count for the new one")
}

func TestAFullBackupCountsFromWhenItWasMade(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	w := &worker{s: backupSettings{Enabled: true, DBName: "fidraq-db"}, dir: t.TempDir(), now: func() time.Time { return now }}
	require.NoError(t, w.recordFullBackup(now.Add(-25*time.Hour)))
	st := w.state(context.Background())
	require.Equal(t, now.Add(-25*time.Hour), st.FullBackup.UTC(), "a restart does not make an old backup look fresh")
	st.ArchiveErr = nil
	st.LocalCopy = now
	now = now.Add(2 * time.Hour)
	var kinds []alertKind
	for _, p := range problems(st, now) {
		kinds = append(kinds, p.Kind)
	}
	require.Contains(t, kinds, backupMissing)
}
