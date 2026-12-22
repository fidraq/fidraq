package main

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func env(values map[string]string) func(string) string {
	return func(k string) string { return values[k] }
}

func good() map[string]string {
	return map[string]string{
		"BACKUP_DESTINATION":       "s3://fidraq-backups/",
		"BACKUP_ACCESS_KEY_ID":     "key",
		"BACKUP_SECRET_ACCESS_KEY": "secret",
	}
}

func with(base map[string]string, k, v string) map[string]string {
	out := map[string]string{}
	for key, value := range base {
		out[key] = value
	}
	out[k] = v
	return out
}

func TestBackupSettingsDefaults(t *testing.T) {
	s, err := loadBackupSettings(env(good()))
	require.NoError(t, err)
	require.True(t, s.Enabled)
	require.Equal(t, "fidraq-db", s.DBName)
	require.Equal(t, "30d", s.Retention)
}

func TestBackupSettingsSayWhatIsWrong(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		says string
	}{
		{"no bucket", map[string]string{}, "set BACKUP_DESTINATION in .env"},
		{"not s3", with(good(), "BACKUP_DESTINATION", "https://bucket"), "must start with s3://"},
		{"bare s3", with(good(), "BACKUP_DESTINATION", "s3://"), "must start with s3://"},
		{"no secret", with(good(), "BACKUP_SECRET_ACCESS_KEY", ""), "set BACKUP_ACCESS_KEY_ID and BACKUP_SECRET_ACCESS_KEY"},
		{"no key id", with(good(), "BACKUP_ACCESS_KEY_ID", ""), "set BACKUP_ACCESS_KEY_ID and BACKUP_SECRET_ACCESS_KEY"},
		{"switch", with(good(), "BACKUPS_ENABLED", "yes"), "BACKUPS_ENABLED must be true or false"},
		{"upper name", with(good(), "DB_NAME", "Fidraq"), "DB_NAME must be lowercase"},
		{"dash at the end", with(good(), "DB_NAME", "fidraq-"), "DB_NAME must be lowercase"},
		{"slash in name", with(good(), "DB_NAME", "a/b"), "DB_NAME must be lowercase"},
		{"retention unit", with(good(), "BACKUP_RETENTION", "30y"), "BACKUP_RETENTION must be"},
		{"retention zero", with(good(), "BACKUP_RETENTION", "0d"), "BACKUP_RETENTION must be"},
		{"retention twice", with(good(), "BACKUP_RETENTION", "30dd"), "BACKUP_RETENTION must be"},
		{"retention padded", with(good(), "BACKUP_RETENTION", "030d"), "BACKUP_RETENTION must be"},
		{"retention signed", with(good(), "BACKUP_RETENTION", "+3d"), "BACKUP_RETENTION must be"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := loadBackupSettings(env(c.env))
			require.ErrorContains(t, err, c.says)
		})
	}
}

func TestBackupsOffNeedNoBucket(t *testing.T) {
	s, err := loadBackupSettings(env(map[string]string{"BACKUPS_ENABLED": "false"}))
	require.NoError(t, err)
	require.False(t, s.Enabled)
}

func TestRetentionPolicies(t *testing.T) {
	for in, want := range map[string]string{
		"30d": "RECOVERY WINDOW OF 30 DAYS",
		"8w":  "RECOVERY WINDOW OF 8 WEEKS",
		"3m":  "RECOVERY WINDOW OF 3 MONTHS",
	} {
		got, err := retentionPolicy(in)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
}

func TestRestorePlan(t *testing.T) {
	p, err := loadRestorePlan(env(map[string]string{}), "fidraq-db")
	require.NoError(t, err)
	require.Empty(t, p.From, "no RESTORE_FROM means a new empty database")

	p, err = loadRestorePlan(env(map[string]string{"RESTORE_FROM": "fidraq-db"}), "fidraq-db-2")
	require.NoError(t, err)
	require.Equal(t, []string{"restore_command=fidraq-postgres wal-restore fidraq-db %f %p", "recovery_target_action=promote"}, p.recoverySettings())

	p, err = loadRestorePlan(env(map[string]string{"RESTORE_FROM": "fidraq-db", "RESTORE_TO": "2026-12-22T13:41:07.5+03:00"}), "fidraq-db-2")
	require.NoError(t, err)
	require.Equal(t, time.Date(2026, 12, 22, 10, 41, 7, 500000000, time.UTC), p.To)
	require.Equal(t, "recovery_target_time=2026-12-22 10:41:07.500000+00", p.recoverySettings()[2], "a time Postgres accepts, in UTC")
}

func TestRestorePlanSaysWhatIsWrong(t *testing.T) {
	_, err := loadRestorePlan(env(map[string]string{"RESTORE_FROM": "fidraq-db"}), "fidraq-db")
	require.ErrorContains(t, err, "give the new database its own DB_NAME in .env, like fidraq-db-2")
	_, err = loadRestorePlan(env(map[string]string{"RESTORE_FROM": "fidraq-db", "RESTORE_TO": "yesterday"}), "fidraq-db-2")
	require.ErrorContains(t, err, "RESTORE_TO must be a moment in UTC, like 2026-12-22T10:41:07Z")
	_, err = loadRestorePlan(env(map[string]string{"RESTORE_FROM": "../etc"}), "fidraq-db-2")
	require.ErrorContains(t, err, "RESTORE_FROM must be lowercase")
}

func TestARestoreMomentMustBeInThePastAndNeedsASource(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	_, err := loadRestorePlanAt(env(map[string]string{"RESTORE_TO": "2026-12-22T10:41:07Z"}), "fidraq-db-2", now)
	require.ErrorContains(t, err, "RESTORE_TO needs RESTORE_FROM")
	_, err = loadRestorePlanAt(env(map[string]string{"RESTORE_FROM": "fidraq-db", "RESTORE_TO": "2026-12-23T10:41:07Z"}), "fidraq-db-2", now)
	require.ErrorContains(t, err, "has not happened yet")
	p, err := loadRestorePlanAt(env(map[string]string{"RESTORE_FROM": "fidraq-db", "RESTORE_TO": "2026-12-22T10:41:07Z"}), "fidraq-db-2", now)
	require.NoError(t, err)
	require.Equal(t, time.Date(2026, 12, 22, 10, 41, 7, 0, time.UTC), p.To)
}
