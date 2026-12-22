package main

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	appRole     = "fidraq"
	appDatabase = "fidraq"
)

var namePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

type backupSettings struct {
	Enabled         bool
	DBName          string
	Destination     string
	Endpoint        string
	AccessKeyID     string
	SecretAccessKey string
	EncryptionKey   string
	Retention       string
}

func checkName(value, setting string) error {
	if !namePattern.MatchString(value) {
		return fmt.Errorf("%s must be lowercase letters, digits and dashes, like fidraq-db, not %q", setting, value)
	}
	return nil
}

func backupsEnabled(getenv func(string) string) (bool, error) {
	switch v := getenv("BACKUPS_ENABLED"); v {
	case "", "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, fmt.Errorf("BACKUPS_ENABLED must be true or false, not %q", v)
	}
}

func loadBackupSettings(getenv func(string) string) (backupSettings, error) {
	enabled, err := backupsEnabled(getenv)
	if err != nil {
		return backupSettings{}, err
	}
	s := backupSettings{
		Enabled:         enabled,
		DBName:          getenv("DB_NAME"),
		Destination:     getenv("BACKUP_DESTINATION"),
		Endpoint:        getenv("BACKUP_ENDPOINT"),
		AccessKeyID:     getenv("BACKUP_ACCESS_KEY_ID"),
		SecretAccessKey: getenv("BACKUP_SECRET_ACCESS_KEY"),
		EncryptionKey:   getenv("BACKUP_ENCRYPTION_KEY"),
		Retention:       getenv("BACKUP_RETENTION"),
	}
	if s.DBName == "" {
		s.DBName = "fidraq-db"
	}
	if s.Retention == "" {
		s.Retention = "30d"
	}
	if err := checkName(s.DBName, "DB_NAME"); err != nil {
		return backupSettings{}, err
	}
	if !s.Enabled {
		return s, nil
	}
	if s.Destination == "" {
		return backupSettings{}, errors.New("set BACKUP_DESTINATION in .env, the bucket the backups go to, like s3://fidraq-backups/. To run with no backups at all, set BACKUPS_ENABLED=false")
	}
	if !strings.HasPrefix(s.Destination, "s3://") || len(s.Destination) == len("s3://") {
		return backupSettings{}, fmt.Errorf("BACKUP_DESTINATION must start with s3://, like s3://fidraq-backups/, not %q", s.Destination)
	}
	if s.AccessKeyID == "" || s.SecretAccessKey == "" {
		return backupSettings{}, errors.New("set BACKUP_ACCESS_KEY_ID and BACKUP_SECRET_ACCESS_KEY in .env, a key for the bucket in BACKUP_DESTINATION")
	}
	if _, err := retentionPolicy(s.Retention); err != nil {
		return backupSettings{}, err
	}
	return s, nil
}

func retentionPolicy(retention string) (string, error) {
	units := map[byte]string{'d': "DAYS", 'w': "WEEKS", 'm': "MONTHS"}
	bad := fmt.Errorf("BACKUP_RETENTION must be a number of days, weeks or months, like 30d, 4w or 3m, not %q", retention)
	if len(retention) < 2 {
		return "", bad
	}
	unit, ok := units[retention[len(retention)-1]]
	if !ok {
		return "", bad
	}
	n, err := strconv.Atoi(retention[:len(retention)-1])
	if err != nil || n < 1 || strconv.Itoa(n) != retention[:len(retention)-1] {
		return "", bad
	}
	return fmt.Sprintf("RECOVERY WINDOW OF %d %s", n, unit), nil
}

type restorePlan struct {
	From string
	To   time.Time
}

func loadRestorePlan(getenv func(string) string, into string) (restorePlan, error) {
	return loadRestorePlanAt(getenv, into, time.Now())
}

func loadRestorePlanAt(getenv func(string) string, into string, now time.Time) (restorePlan, error) {
	p := restorePlan{From: getenv("RESTORE_FROM")}
	if p.From == "" {
		if getenv("RESTORE_TO") != "" {
			return restorePlan{}, errors.New("RESTORE_TO needs RESTORE_FROM, the database to restore from, like RESTORE_FROM=fidraq-db")
		}
		return p, nil
	}
	if err := checkName(p.From, "RESTORE_FROM"); err != nil {
		return restorePlan{}, err
	}
	if p.From == into {
		return restorePlan{}, fmt.Errorf("RESTORE_FROM and DB_NAME are both %s: give the new database its own DB_NAME in .env, like %s-2", into, into)
	}
	if to := getenv("RESTORE_TO"); to != "" {
		t, err := time.Parse(time.RFC3339Nano, to)
		if err != nil {
			return restorePlan{}, fmt.Errorf("RESTORE_TO must be a moment in UTC, like 2026-12-22T10:41:07Z, not %q", to)
		}
		p.To = t.UTC()
		if p.To.After(now) {
			return restorePlan{}, fmt.Errorf("RESTORE_TO is %s, which has not happened yet: pick a moment in the past, or leave RESTORE_TO out to restore to the latest change", to)
		}
	}
	return p, nil
}

func (p restorePlan) target() string {
	if p.To.IsZero() {
		return ""
	}
	return p.To.Format("2006-01-02 15:04:05.000000") + "+00"
}

func (p restorePlan) recoverySettings() []string {
	settings := []string{
		"restore_command=fidraq-postgres wal-restore " + p.From + " %f %p",
		"recovery_target_action=promote",
	}
	if t := p.target(); t != "" {
		settings = append(settings, "recovery_target_time="+t)
	}
	return settings
}
