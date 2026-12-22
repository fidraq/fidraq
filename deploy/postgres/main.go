package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
)

var commands = map[string]func(context.Context, []string) error{
	"run":             run,
	"wal-archive":     walArchive,
	"wal-restore":     walRestore,
	"backups":         backups,
	"backup":          backupNow,
	"flush":           flush,
	"health":          health,
	"ready":           ready,
	"list":            list,
	"create-app-role": createAppRole,
}

const usage = `usage: fidraq-postgres <command>

  run [postgres args]   start Postgres: check the backup settings, restore if asked, send every change to the bucket
  wal-archive <path>    send one log file to the bucket (Postgres calls this)
  wal-restore <db> <file> <path>
                        fetch one log file during a restore (Postgres calls this)
  backups               the nightly full backup, old backup cleanup, the local copy, and alerts
  backup                send a full backup to the bucket now
  flush                 send every change made so far to the bucket, and wait until it is there
  health                say whether the backups are up to date
  ready                 say whether Postgres is up and not restoring
  list                  list the full backups in the bucket
  create-app-role       make Fidraq's role and database (the first start calls this)`

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	command, ok := commands[os.Args[1]]
	if !ok {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	err := command(ctx, os.Args[2:])
	stop()
	if err == nil {
		return
	}
	var status exitStatus
	if errors.As(err, &status) {
		os.Exit(int(status))
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(exit.ExitCode())
	}
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
