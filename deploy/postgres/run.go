package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

const (
	entrypoint  = "docker-entrypoint.sh"
	restoreFile = "fidraq-restore.conf"
	initdbArgs  = "--encoding=UTF8 --locale=C.UTF-8 --locale-provider=builtin --builtin-locale=C.UTF-8"
)

func dataDir() string {
	if d := os.Getenv("PGDATA"); d != "" {
		return d
	}
	return "/var/lib/postgresql/19/docker"
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] != "postgres" {
		return execEntrypoint(args)
	}
	if os.Getenv("DB_PASSWORD") == "" {
		return errors.New("set POSTGRES_PASSWORD in .env, make one with openssl rand -hex 24")
	}
	superuserPassword, err := randomSecret()
	if err != nil {
		return err
	}
	for k, v := range map[string]string{
		"POSTGRES_USER":        "postgres",
		"POSTGRES_DB":          "postgres",
		"POSTGRES_PASSWORD":    superuserPassword,
		"POSTGRES_INITDB_ARGS": initdbArgs,
	} {
		if err := os.Setenv(k, v); err != nil {
			return err
		}
	}
	s, err := loadBackupSettings(os.Getenv)
	if err != nil {
		return err
	}
	if !s.Enabled {
		if os.Getenv("RESTORE_FROM") != "" || os.Getenv("RESTORE_TO") != "" {
			return errors.New("RESTORE_FROM and RESTORE_TO need backups: set BACKUPS_ENABLED=true and the bucket settings")
		}
		slog.Warn("backups are off: nothing copies this database to a bucket")
		if err := os.RemoveAll(dataDir() + ".restoring"); err != nil {
			return err
		}
		return execEntrypoint(args)
	}
	plan, err := loadRestorePlan(os.Getenv, s.DBName)
	if err != nil {
		return err
	}
	pgdata := dataDir()
	if !initialized(pgdata) {
		if err := prepare(ctx, s, plan, pgdata); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(pgdata + ".restoring"); err != nil {
		return err
	}
	recovery, err := recoveryFlags(pgdata)
	if err != nil {
		return err
	}
	return execEntrypoint(postgresArgs(args, recovery))
}

func postgresArgs(args, recovery []string) []string {
	out := append([]string{}, args...)
	out = append(out, "-c", "archive_mode=on", "-c", "archive_timeout=60", "-c", "archive_command=fidraq-postgres wal-archive %p")
	return append(out, recovery...)
}

func initialized(pgdata string) bool {
	info, err := os.Stat(filepath.Join(pgdata, "PG_VERSION"))
	return err == nil && info.Size() > 0
}

func prepare(ctx context.Context, s backupSettings, plan restorePlan, pgdata string) error {
	b := newBarman(s)
	check, err := b.command(ctx, "check-wal-archive", s.Destination, s.DBName)
	if err != nil {
		return err
	}
	if err := asPostgres(check); err != nil {
		return err
	}
	out, err := check.CombinedOutput()
	if err := archiveCheckError(err, strings.TrimSpace(string(out)), s, plan); err != nil {
		return err
	}
	if plan.From == "" {
		return nil
	}
	return restore(ctx, b, plan, pgdata)
}

func archiveCheckError(err error, said string, s backupSettings, plan restorePlan) error {
	if err == nil {
		return nil
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != walNotFound {
		where := s.Destination
		if s.Endpoint != "" {
			where += " at " + s.Endpoint
		}
		return fmt.Errorf("cannot reach the bucket %s: check BACKUP_DESTINATION, BACKUP_ENDPOINT and the bucket key in .env (barman said: %s)", where, said)
	}
	if plan.From != "" {
		return fmt.Errorf("the bucket already holds backups of a database named %s: pick a DB_NAME it has never seen (barman said: %s)", s.DBName, said)
	}
	return fmt.Errorf("the bucket already holds backups of a database named %s. To bring that database back, set RESTORE_FROM=%s and a new DB_NAME, like %s-2. To start an empty one, pick a DB_NAME the bucket has never seen (barman said: %s)", s.DBName, s.DBName, s.DBName, said)
}

func restore(ctx context.Context, b barman, plan restorePlan, pgdata string) error {
	if plan.To.IsZero() {
		slog.Info("restoring the latest change", "from", plan.From, "bucket", b.s.Destination)
	} else {
		slog.Info("restoring to a moment", "from", plan.From, "bucket", b.s.Destination, "to", plan.To.Format("2006-01-02T15:04:05Z07:00"))
	}
	part := pgdata + ".restoring"
	if err := os.RemoveAll(part); err != nil {
		return err
	}
	if err := os.MkdirAll(part, 0o700); err != nil {
		return err
	}
	if err := chownToPostgres(filepath.Dir(pgdata), part); err != nil {
		return err
	}
	args := []string{}
	if t := plan.target(); t != "" {
		args = append(args, "--target-time", t)
	}
	cmd, err := b.command(ctx, "restore", append(args, b.s.Destination, plan.From, "auto", part)...)
	if err != nil {
		return err
	}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := asPostgres(cmd); err != nil {
		return err
	}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("restore %s from the bucket: %w", plan.From, err)
	}
	settings := strings.Join(plan.recoverySettings(), "\n") + "\n"
	if err := os.WriteFile(filepath.Join(part, restoreFile), []byte(settings), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(part, "recovery.signal"), nil, 0o600); err != nil {
		return err
	}
	if err := chownToPostgres(filepath.Join(part, restoreFile), filepath.Join(part, "recovery.signal")); err != nil {
		return err
	}
	if err := os.RemoveAll(pgdata); err != nil {
		return err
	}
	return os.Rename(part, pgdata)
}

func recoveryFlags(pgdata string) ([]string, error) {
	path := filepath.Join(pgdata, restoreFile)
	settings, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(pgdata, "recovery.signal")); errors.Is(err, os.ErrNotExist) {
		return nil, os.Remove(path)
	}
	var flags []string
	for _, line := range strings.Split(string(settings), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			flags = append(flags, "-c", line)
		}
	}
	return flags, nil
}

func execEntrypoint(args []string) error {
	path, err := exec.LookPath(entrypoint)
	if err != nil {
		return err
	}
	return syscall.Exec(path, append([]string{entrypoint}, args...), os.Environ())
}

func randomSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawStdEncoding.EncodeToString(b), nil
}

func postgresIDs() (int, int, error) {
	u, err := user.Lookup("postgres")
	if err != nil {
		return 0, 0, err
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return 0, 0, err
	}
	gid, err := strconv.Atoi(u.Gid)
	if err != nil {
		return 0, 0, err
	}
	return uid, gid, nil
}

func asPostgres(cmd *exec.Cmd) error {
	if os.Getuid() != 0 {
		return nil
	}
	uid, gid, err := postgresIDs()
	if err != nil {
		return err
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}}
	cmd.Env = append(cmd.Env, "HOME=/var/lib/postgresql")
	return nil
}

func chownToPostgres(paths ...string) error {
	if os.Getuid() != 0 {
		return nil
	}
	uid, gid, err := postgresIDs()
	if err != nil {
		return err
	}
	for _, p := range paths {
		if err := os.Chown(p, uid, gid); err != nil {
			return err
		}
	}
	return nil
}
