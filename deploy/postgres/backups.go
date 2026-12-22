package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	copyTimeLayout = "2006-01-02T1504Z"
	backupsDir     = "/backups"
	nightlyHourUTC = 3
	fullBackupDue  = 24 * time.Hour
	staleAfter     = 26 * time.Hour
	logFailingFor  = 5 * time.Minute
	watchEvery     = time.Minute
)

type worker struct {
	s        backupSettings
	b        barman
	alerts   *alerter
	dir      string
	keepDays int
	now      func() time.Time
}

func newWorker() (*worker, error) {
	s, err := loadBackupSettings(os.Getenv)
	if err != nil {
		return nil, err
	}
	keepDays := 14
	if v := os.Getenv("DUMP_KEEP_DAYS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return nil, fmt.Errorf("DUMP_KEEP_DAYS must be a number of days, like 14, not %q", v)
		}
		keepDays = n
	}
	return &worker{s: s, b: newBarman(s), alerts: newAlerter(os.Getenv("ALERT_WEBHOOK_URL"), s.DBName), dir: backupsDir, keepDays: keepDays, now: time.Now}, nil
}

func (w *worker) marker() string {
	return filepath.Join(w.dir, ".full-backup-"+w.s.DBName)
}

func (w *worker) recordFullBackup(at time.Time) error {
	return touch(w.marker(), at)
}

func backups(ctx context.Context, _ []string) error {
	syscall.Umask(0o077)
	w, err := newWorker()
	if err != nil {
		return err
	}
	defer w.alerts.flushWithin(alertFlushLimit)
	if !w.s.Enabled {
		slog.Warn("backups are off: only local copies are made, on this machine")
	}
	if err := waitForDatabase(ctx); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	if w.s.Enabled {
		latest, err := w.latestFullBackup(ctx)
		if err != nil || w.now().Sub(latest) > fullBackupDue {
			w.fullBackup(ctx, "first")
		} else if err := w.recordFullBackup(latest); err != nil {
			return err
		}
	}
	if newest, _ := w.newestDump(); w.now().Sub(newest) > fullBackupDue {
		w.dump(ctx)
	}
	go w.watch(ctx)
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(time.Until(nextNightly(w.now()))):
		}
		if w.s.Enabled {
			w.fullBackup(ctx, "nightly")
		}
		w.dump(ctx)
	}
}

func backupNow(ctx context.Context, _ []string) error {
	syscall.Umask(0o077)
	w, err := newWorker()
	if err != nil {
		return err
	}
	if !w.s.Enabled {
		return errors.New("backups are off (BACKUPS_ENABLED=false), so there is no bucket to back up to")
	}
	defer w.alerts.flushWithin(alertFlushLimit)
	if !w.fullBackup(ctx, "manual") {
		return errors.New("the full backup failed; see the lines above")
	}
	return nil
}

func nextNightly(now time.Time) time.Time {
	now = now.UTC()
	next := time.Date(now.Year(), now.Month(), now.Day(), nightlyHourUTC, 0, 0, 0, time.UTC)
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	return next
}

func waitForDatabase(ctx context.Context) error {
	for {
		ok, err := queryBool(ctx, "SELECT NOT pg_is_in_recovery() AND to_regclass('payments.schema_migrations') IS NOT NULL")
		if err == nil && ok {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
}

func connect(ctx context.Context) (*pgx.Conn, error) {
	return pgx.Connect(ctx, "")
}

func closeConn(conn *pgx.Conn) {
	if err := conn.Close(context.Background()); err != nil {
		slog.Warn("could not close the database connection", "error", err)
	}
}

func queryBool(ctx context.Context, sql string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, err := connect(ctx)
	if err != nil {
		return false, err
	}
	defer closeConn(conn)
	var v bool
	err = conn.QueryRow(ctx, sql).Scan(&v)
	return v, err
}

type backupList struct {
	Backups []struct {
		Status     string `json:"status"`
		EndTimeISO string `json:"end_time_iso"`
	} `json:"backups_list"`
}

func latestFullBackup(listing []byte) (time.Time, error) {
	var l backupList
	if err := json.Unmarshal(listing, &l); err != nil {
		return time.Time{}, fmt.Errorf("read barman's list of backups: %w", err)
	}
	var latest time.Time
	for _, b := range l.Backups {
		if b.Status != "DONE" || b.EndTimeISO == "" {
			continue
		}
		end, err := time.Parse(time.RFC3339Nano, b.EndTimeISO)
		if err != nil {
			return time.Time{}, fmt.Errorf("read barman's list of backups: %w", err)
		}
		if end.After(latest) {
			latest = end
		}
	}
	return latest, nil
}

func (w *worker) latestFullBackup(ctx context.Context) (time.Time, error) {
	out, err := w.b.output(ctx, "backup-list", "--format", "json", w.s.Destination, w.s.DBName)
	if err != nil {
		return time.Time{}, err
	}
	return latestFullBackup(out)
}

func (w *worker) fullBackup(ctx context.Context, kind string) bool {
	started := w.now()
	name := kind + "-" + started.UTC().Format(copyTimeLayout)
	err := w.b.run(ctx, "backup", "--zstd", "--name", name, "-h", os.Getenv("PGHOST"), "-U", os.Getenv("PGUSER"), "-d", appDatabase, w.s.Destination, w.s.DBName)
	if ctx.Err() != nil {
		slog.Info("stopped before the full backup finished; it runs again at the next start", "db_name", w.s.DBName)
		return false
	}
	if err != nil {
		w.alerts.raise(ctx, backupFailed, "the full backup of "+w.s.DBName+" failed; the earlier ones are kept", err)
		return false
	}
	if err := w.recordFullBackup(w.now()); err != nil {
		slog.Error("could not note the full backup", "error", err)
	}
	slog.Info("full backup sent to the bucket", "db_name", w.s.DBName, "bucket", w.s.Destination, "took", w.now().Sub(started).Round(time.Second).String())
	policy, err := retentionPolicy(w.s.Retention)
	if err == nil {
		err = w.b.run(ctx, "backup-delete", "--retention-policy", policy, w.s.Destination, w.s.DBName)
	}
	if err != nil {
		slog.Error("could not delete backups older than "+w.s.Retention+"; they are kept and tried again tomorrow", "error", err)
	}
	return true
}

type localCopy struct {
	path   string
	dbName string
	at     time.Time
}

func localCopyName(dbName string, at time.Time) string {
	return dbName + "-" + at.UTC().Format(copyTimeLayout) + ".dump"
}

func parseLocalCopy(name string) (localCopy, bool) {
	stem, ok := strings.CutSuffix(name, ".dump")
	if !ok || len(stem) < len(copyTimeLayout)+2 || stem[len(stem)-len(copyTimeLayout)-1] != '-' {
		return localCopy{}, false
	}
	at, err := time.Parse(copyTimeLayout, stem[len(stem)-len(copyTimeLayout):])
	dbName := stem[:len(stem)-len(copyTimeLayout)-1]
	if err != nil || checkName(dbName, "") != nil {
		return localCopy{}, false
	}
	return localCopy{dbName: dbName, at: at}, true
}

func (w *worker) localCopies() ([]localCopy, error) {
	entries, err := os.ReadDir(w.dir)
	if err != nil {
		return nil, err
	}
	var copies []localCopy
	for _, e := range entries {
		c, ok := parseLocalCopy(e.Name())
		if !ok || !e.Type().IsRegular() {
			continue
		}
		c.path = filepath.Join(w.dir, e.Name())
		copies = append(copies, c)
	}
	sort.Slice(copies, func(i, j int) bool { return copies[i].at.Before(copies[j].at) })
	return copies, nil
}

func (w *worker) newestDump() (time.Time, error) {
	copies, err := w.localCopies()
	if err != nil {
		return time.Time{}, err
	}
	var newest time.Time
	for _, c := range copies {
		if c.dbName != w.s.DBName {
			continue
		}
		if c.at.After(newest) {
			newest = c.at
		}
	}
	return newest, nil
}

func (w *worker) dump(ctx context.Context) {
	name := filepath.Join(w.dir, localCopyName(w.s.DBName, w.now()))
	part := name + ".part"
	err := runQuiet(exec.CommandContext(ctx, "pg_dump", "-Fc", "-f", part))
	if err == nil {
		err = runQuiet(exec.CommandContext(ctx, "pg_restore", "--list", part))
	}
	if err == nil {
		err = os.Rename(part, name)
	}
	if err != nil {
		if removeErr := os.Remove(part); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			slog.Warn("could not remove a half-written local copy", "path", part, "error", removeErr)
		}
		if ctx.Err() != nil {
			slog.Info("stopped before the local copy finished; it runs again at the next start", "db_name", w.s.DBName)
			return
		}
		w.alerts.raise(ctx, localCopyFailed, "the local copy of "+w.s.DBName+" failed; the earlier ones are kept", err)
		return
	}
	if info, err := os.Stat(name); err == nil {
		slog.Info("local copy saved", "path", name, "size", fmt.Sprintf("%.1f MB", float64(info.Size())/1e6))
	}
	w.prune()
}

func (w *worker) prune() {
	copies, err := w.localCopies()
	if err != nil {
		slog.Error("could not list the local copies to delete old ones", "error", err)
		return
	}
	cutoff := w.now().Add(-time.Duration(w.keepDays) * 24 * time.Hour)
	for _, c := range copies {
		if c.at.Before(cutoff) {
			if err := os.Remove(c.path); err != nil {
				slog.Error("could not delete an old local copy", "path", c.path, "error", err)
			}
		}
	}
}

func runQuiet(cmd *exec.Cmd) error {
	tail := &lastBytes{max: 2048}
	cmd.Stderr = tail
	if err := cmd.Run(); err != nil {
		return commandError{tool: filepath.Base(cmd.Path), err: err, output: tail.String()}
	}
	return nil
}

func touch(path string, at time.Time) error {
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		return err
	}
	return os.Chtimes(path, at, at)
}

type archiver struct {
	LastArchived *time.Time
	LastFailed   *time.Time
}

func (a archiver) failing() bool {
	if a.LastFailed == nil {
		return false
	}
	return a.LastArchived == nil || !a.LastArchived.After(*a.LastFailed)
}

func readArchiver(ctx context.Context) (archiver, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, err := connect(ctx)
	if err != nil {
		return archiver{}, err
	}
	defer closeConn(conn)
	var a archiver
	err = conn.QueryRow(ctx, "SELECT last_archived_time, last_failed_time FROM pg_stat_archiver").Scan(&a.LastArchived, &a.LastFailed)
	return a, err
}

type state struct {
	Enabled    bool
	DBName     string
	FullBackup time.Time
	LocalCopy  time.Time
	Archiver   archiver
	ArchiveErr error
}

type problem struct {
	Kind    alertKind
	Message string
}

func lastArchived(a archiver) string {
	if a.LastArchived == nil {
		return ""
	}
	return ", the last ones went at " + a.LastArchived.UTC().Format(time.RFC3339)
}

func problems(s state, now time.Time) []problem {
	var found []problem
	if s.Enabled {
		if now.Sub(s.FullBackup) > staleAfter {
			found = append(found, problem{backupMissing, fmt.Sprintf("no full backup of %s has reached the bucket in the last %d hours", s.DBName, int(staleAfter.Hours()))})
		}
		if s.ArchiveErr != nil {
			found = append(found, problem{logBackupFailing, "cannot ask the database how its log backup is going: " + s.ArchiveErr.Error()})
		} else if s.Archiver.failing() {
			found = append(found, problem{logBackupFailing, "the database cannot send its changes to the bucket" + lastArchived(s.Archiver) + "; see docker compose logs db"})
		}
	}
	if now.Sub(s.LocalCopy) > staleAfter {
		found = append(found, problem{localCopyFailed, fmt.Sprintf("no local copy has been saved in the last %d hours", int(staleAfter.Hours()))})
	}
	return found
}

func (w *worker) state(ctx context.Context) state {
	st := state{Enabled: w.s.Enabled, DBName: w.s.DBName}
	if info, err := os.Stat(w.marker()); err == nil {
		st.FullBackup = info.ModTime()
	}
	st.LocalCopy, _ = w.newestDump()
	if w.s.Enabled {
		st.Archiver, st.ArchiveErr = readArchiver(ctx)
	}
	return st
}

type watcher struct {
	failingFrom time.Time
}

func (wt *watcher) toRaise(found []problem, now time.Time) []problem {
	var raise []problem
	failing := false
	for _, p := range found {
		if p.Kind != logBackupFailing {
			raise = append(raise, p)
			continue
		}
		failing = true
		if wt.failingFrom.IsZero() {
			wt.failingFrom = now
		}
		if now.Sub(wt.failingFrom) >= logFailingFor {
			raise = append(raise, p)
		}
	}
	if !failing {
		wt.failingFrom = time.Time{}
	}
	return raise
}

func (w *worker) watch(ctx context.Context) {
	var wt watcher
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(watchEvery):
		}
		now := w.now()
		for _, p := range wt.toRaise(problems(w.state(ctx), now), now) {
			w.alerts.raise(ctx, p.Kind, p.Message, nil)
		}
	}
}

func health(ctx context.Context, _ []string) error {
	w, err := newWorker()
	if err != nil {
		return err
	}
	found := problems(w.state(ctx), w.now())
	if len(found) == 0 {
		fmt.Println("backups are up to date")
		return nil
	}
	messages := make([]string, len(found))
	for i, p := range found {
		messages[i] = p.Message
	}
	return errors.New(strings.Join(messages, "; "))
}
