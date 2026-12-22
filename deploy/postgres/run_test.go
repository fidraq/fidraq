package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRestoreSettingsApplyOnlyWhileRestoring(t *testing.T) {
	pgdata := t.TempDir()
	flags, err := recoveryFlags(pgdata)
	require.NoError(t, err)
	require.Empty(t, flags)

	conf := filepath.Join(pgdata, restoreFile)
	require.NoError(t, os.WriteFile(conf, []byte("restore_command=fidraq-postgres wal-restore fidraq-db %f %p\nrecovery_target_action=promote\n\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(pgdata, "recovery.signal"), nil, 0o600))
	flags, err = recoveryFlags(pgdata)
	require.NoError(t, err)
	require.Equal(t, []string{"-c", "restore_command=fidraq-postgres wal-restore fidraq-db %f %p", "-c", "recovery_target_action=promote"}, flags)

	require.NoError(t, os.Remove(filepath.Join(pgdata, "recovery.signal")))
	flags, err = recoveryFlags(pgdata)
	require.NoError(t, err)
	require.Empty(t, flags, "once Postgres finished restoring, the settings are gone")
	_, err = os.Stat(conf)
	require.ErrorIs(t, err, os.ErrNotExist, "and the next start clears them away")
}

func TestInitialized(t *testing.T) {
	pgdata := t.TempDir()
	require.False(t, initialized(pgdata))
	require.NoError(t, os.WriteFile(filepath.Join(pgdata, "PG_VERSION"), nil, 0o600))
	require.False(t, initialized(pgdata), "an empty PG_VERSION is a start that never finished")
	require.NoError(t, os.WriteFile(filepath.Join(pgdata, "PG_VERSION"), []byte("19\n"), 0o600))
	require.True(t, initialized(pgdata))
}

func TestTheArchiveCheckTellsAnUnreachableBucketFromAUsedName(t *testing.T) {
	s := backupSettings{DBName: "fidraq-db", Destination: "s3://fidraq-backups/", Endpoint: "https://example.r2.cloudflarestorage.com"}
	require.NoError(t, archiveCheckError(nil, "", s, restorePlan{}))
	require.ErrorContains(t, archiveCheckError(exitWith(t, 1), "has WALs", s, restorePlan{}), "the bucket already holds backups of a database named fidraq-db. To bring that database back, set RESTORE_FROM=fidraq-db")
	require.ErrorContains(t, archiveCheckError(exitWith(t, 1), "has WALs", s, restorePlan{From: "fidraq-db-1"}), "pick a DB_NAME it has never seen")
	for _, code := range []int{2, 4} {
		err := archiveCheckError(exitWith(t, code), "Could not connect", s, restorePlan{})
		require.ErrorContains(t, err, "cannot reach the bucket s3://fidraq-backups/ at https://example.r2.cloudflarestorage.com: check BACKUP_DESTINATION, BACKUP_ENDPOINT and the bucket key")
		require.NotContains(t, err.Error(), "RESTORE_FROM", "a typo in the endpoint must not send anyone off restoring")
	}
}

func TestPostgresGetsArchivingAndThenTheRestoreSettings(t *testing.T) {
	require.Equal(t, []string{"postgres", "-c", "archive_mode=on", "-c", "archive_timeout=60", "-c", "archive_command=fidraq-postgres wal-archive %p", "-c", "restore_command=x"},
		postgresArgs([]string{"postgres"}, []string{"-c", "restore_command=x"}))
	args := []string{"postgres"}
	_ = postgresArgs(args[:1:1], nil)
	require.Equal(t, []string{"postgres"}, args, "the caller's arguments are left alone")
}

func fakeBarman(t *testing.T, scripts map[string]string) {
	dir := t.TempDir()
	for name, body := range scripts {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "barman-cloud-"+name), []byte("#!/bin/sh\n"+body+"\n"), 0o700))
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestARestoreLandsWholeOrNotAtAll(t *testing.T) {
	s := backupSettings{Enabled: true, DBName: "fidraq-db-2", Destination: "s3://fidraq-backups/", AccessKeyID: "id", SecretAccessKey: "secret", Retention: "30d"}
	plan := restorePlan{From: "fidraq-db", To: time.Date(2026, 12, 22, 10, 41, 7, 0, time.UTC)}
	pgdata := filepath.Join(t.TempDir(), "19", "docker")

	fakeBarman(t, map[string]string{
		"check-wal-archive": "exit 0",
		"restore":           `for last; do :; done; mkdir -p "$last/base" && echo 19 > "$last/PG_VERSION" && echo "$@" > "$last/args"`,
	})
	require.NoError(t, prepare(context.Background(), s, plan, pgdata))
	require.True(t, initialized(pgdata))
	args, err := os.ReadFile(filepath.Join(pgdata, "args"))
	require.NoError(t, err)
	require.Contains(t, string(args), "--target-time 2026-12-22 10:41:07.000000+00 s3://fidraq-backups/ fidraq-db auto "+pgdata+".restoring")
	conf, err := os.ReadFile(filepath.Join(pgdata, restoreFile))
	require.NoError(t, err)
	require.Equal(t, "restore_command=fidraq-postgres wal-restore fidraq-db %f %p\nrecovery_target_action=promote\nrecovery_target_time=2026-12-22 10:41:07.000000+00\n", string(conf))
	_, err = os.Stat(filepath.Join(pgdata, "recovery.signal"))
	require.NoError(t, err)
	_, err = os.Stat(pgdata + ".restoring")
	require.ErrorIs(t, err, os.ErrNotExist)

	broken := filepath.Join(t.TempDir(), "19", "docker")
	fakeBarman(t, map[string]string{
		"check-wal-archive": "exit 0",
		"restore":           `for last; do :; done; echo 19 > "$last/PG_VERSION"; exit 2`,
	})
	require.Error(t, prepare(context.Background(), s, plan, broken))
	require.False(t, initialized(broken), "a restore that stopped halfway never looks like a database")

	fakeBarman(t, map[string]string{"check-wal-archive": "echo 'Expected empty archive' >&2; exit 1"})
	require.ErrorContains(t, prepare(context.Background(), s, plan, filepath.Join(t.TempDir(), "x")), "pick a DB_NAME it has never seen (barman said: Expected empty archive)")
}
