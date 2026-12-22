package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"time"

	"github.com/jackc/pgx/v5"
)

type exitStatus int

func (e exitStatus) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

const (
	walNotFound      = 1
	stopTheRestore   = 255
	flushWaitLimit   = 5 * time.Minute
	flushCheckPeriod = time.Second
)

func walArchive(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: fidraq-postgres wal-archive <path>")
	}
	s, err := loadBackupSettings(os.Getenv)
	if err != nil {
		return err
	}
	return newBarman(s).run(ctx, "wal-archive", "--zstd", s.Destination, s.DBName, args[0])
}

func walRestore(ctx context.Context, args []string) error {
	return restoreExit(fetchWAL(ctx, args))
}

func fetchWAL(ctx context.Context, args []string) error {
	if len(args) != 3 {
		return errors.New("usage: fidraq-postgres wal-restore <database> <file> <path>")
	}
	s, err := loadBackupSettings(os.Getenv)
	if err != nil {
		return err
	}
	if err := checkName(args[0], "the database to restore from"); err != nil {
		return err
	}
	return newBarman(s).run(ctx, "wal-restore", s.Destination, args[0], args[1], args[2])
}

func restoreExit(err error) error {
	if err == nil {
		return nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == walNotFound {
		return exitStatus(walNotFound)
	}
	slog.Error("could not fetch a log file from the bucket, so the restore stops here and starts again, rather than ending early without the newest changes", "error", err)
	return exitStatus(stopTheRestore)
}

func list(ctx context.Context, _ []string) error {
	s, err := loadBackupSettings(os.Getenv)
	if err != nil {
		return err
	}
	if !s.Enabled {
		return errors.New("backups are off (BACKUPS_ENABLED=false), so the bucket holds none")
	}
	return newBarman(s).run(ctx, "backup-list", s.Destination, s.DBName)
}

func flush(ctx context.Context, _ []string) error {
	s, err := loadBackupSettings(os.Getenv)
	if err != nil {
		return err
	}
	if !s.Enabled {
		return errors.New("backups are off (BACKUPS_ENABLED=false), so there is no bucket to send the changes to")
	}
	ctx, cancel := context.WithTimeout(ctx, flushWaitLimit)
	defer cancel()
	conn, err := connect(ctx)
	if err != nil {
		return err
	}
	defer closeConn(conn)
	var last string
	var recovering bool
	if err := conn.QueryRow(ctx, "SELECT pg_is_in_recovery()").Scan(&recovering); err != nil {
		return err
	}
	if recovering {
		return errors.New("the database is still being restored, so it has no changes of its own to send yet")
	}
	if err := conn.QueryRow(ctx, "SELECT pg_walfile_name(pg_switch_wal() - 1)").Scan(&last); err != nil {
		return err
	}
	for {
		var a archiver
		var sent bool
		err := conn.QueryRow(ctx, "SELECT last_archived_time, last_failed_time, coalesce(last_archived_wal COLLATE \"C\" >= $1, false) FROM pg_stat_archiver", last).Scan(&a.LastArchived, &a.LastFailed, &sent)
		if err != nil {
			return fmt.Errorf("the changes up to %s are not confirmed in the bucket: %w", last, err)
		}
		if sent {
			fmt.Println("every change so far is in the bucket, up to log file " + last)
			return nil
		}
		select {
		case <-ctx.Done():
			reason := "Postgres has not sent them yet"
			if a.failing() {
				reason = "Postgres cannot send them; see docker compose logs db"
			}
			return fmt.Errorf("the changes up to %s are not in the bucket after %s: %s", last, flushWaitLimit, reason)
		case <-time.After(flushCheckPeriod):
		}
	}
}

func ready(ctx context.Context, _ []string) error {
	if _, err := os.Stat(dataDir() + ".restoring"); err == nil {
		return errors.New("the database is still being restored from the bucket; docker compose logs -f db shows how far it is")
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, "host=127.0.0.1 user=postgres dbname="+appDatabase+" sslmode=disable")
	if err != nil {
		return fmt.Errorf("postgres does not answer on its own address yet: %w", err)
	}
	defer closeConn(conn)
	var primary bool
	if err := conn.QueryRow(ctx, "SELECT NOT pg_is_in_recovery()").Scan(&primary); err != nil {
		return err
	}
	if !primary {
		return errors.New("postgres is still replaying the changes it restored; docker compose logs -f db shows how far it is")
	}
	return nil
}

func createAppRole(ctx context.Context, _ []string) error {
	password := os.Getenv("DB_PASSWORD")
	if password == "" {
		return errors.New("set POSTGRES_PASSWORD in .env, make one with openssl rand -hex 24")
	}
	conn, err := pgx.Connect(ctx, "user=postgres dbname=postgres")
	if err != nil {
		return err
	}
	defer closeConn(conn)
	return createRole(ctx, conn, appRole, appDatabase, password)
}

func createRole(ctx context.Context, conn *pgx.Conn, role, database, password string) error {
	var create string
	if err := conn.QueryRow(ctx, "SELECT format('CREATE ROLE %I LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD %L', $1::text, $2::text)", role, password).Scan(&create); err != nil {
		return err
	}
	if _, err := conn.Exec(ctx, create); err != nil {
		return fmt.Errorf("create the %s role: %w", role, err)
	}
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{database}.Sanitize()+" OWNER "+pgx.Identifier{role}.Sanitize()); err != nil {
		return fmt.Errorf("create the %s database: %w", database, err)
	}
	return nil
}
