package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
)

type barman struct {
	s      backupSettings
	keyDir string
}

func newBarman(s backupSettings) barman {
	return barman{s: s, keyDir: os.TempDir()}
}

func (b barman) keyFile() string {
	return filepath.Join(b.keyDir, fmt.Sprintf("fidraq-backup-key-%d", os.Getuid()))
}

func (b barman) args(tool string, rest ...string) ([]string, error) {
	args := []string{"--cloud-provider", "aws-s3"}
	if b.s.Endpoint != "" {
		args = append(args, "--endpoint-url", b.s.Endpoint)
	}
	if b.s.EncryptionKey != "" && tool != "check-wal-archive" {
		path, err := b.writeKey()
		if err != nil {
			return nil, err
		}
		args = append(args, "--sse-customer-key", "file://"+path)
	}
	return append(args, rest...), nil
}

func (b barman) writeKey() (string, error) {
	path := b.keyFile()
	if current, err := os.ReadFile(path); err == nil && string(current) == b.s.EncryptionKey {
		return path, nil
	}
	part, err := os.CreateTemp(b.keyDir, filepath.Base(path)+".*")
	if err != nil {
		return "", fmt.Errorf("write the backup encryption key for barman: %w", err)
	}
	_, err = part.WriteString(b.s.EncryptionKey)
	if closeErr := part.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = chownToPostgres(part.Name())
	}
	if err == nil {
		err = os.Rename(part.Name(), path)
	}
	if err != nil {
		if removeErr := os.Remove(part.Name()); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			slog.Warn("could not remove a half-written key file", "path", part.Name(), "error", removeErr)
		}
		return "", fmt.Errorf("write the backup encryption key for barman: %w", err)
	}
	return path, nil
}

func (b barman) command(ctx context.Context, tool string, rest ...string) (*exec.Cmd, error) {
	args, err := b.args(tool, rest...)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "barman-cloud-"+tool, args...)
	cmd.Env = append(os.Environ(), "AWS_ACCESS_KEY_ID="+b.s.AccessKeyID, "AWS_SECRET_ACCESS_KEY="+b.s.SecretAccessKey)
	return cmd, nil
}

func (b barman) run(ctx context.Context, tool string, rest ...string) error {
	cmd, err := b.command(ctx, tool, rest...)
	if err != nil {
		return err
	}
	tail := &lastBytes{max: 2048}
	cmd.Stdout = os.Stdout
	cmd.Stderr = io.MultiWriter(os.Stderr, tail)
	if err := cmd.Run(); err != nil {
		return commandError{tool: "barman-cloud-" + tool, err: err, output: tail.String()}
	}
	return nil
}

func (b barman) output(ctx context.Context, tool string, rest ...string) ([]byte, error) {
	cmd, err := b.command(ctx, tool, rest...)
	if err != nil {
		return nil, err
	}
	tail := &lastBytes{max: 2048}
	cmd.Stderr = io.MultiWriter(os.Stderr, tail)
	out, err := cmd.Output()
	if err != nil {
		return nil, commandError{tool: "barman-cloud-" + tool, err: err, output: tail.String()}
	}
	return out, nil
}

type commandError struct {
	tool   string
	err    error
	output string
}

func (e commandError) Error() string {
	if e.output == "" {
		return fmt.Sprintf("%s: %v", e.tool, e.err)
	}
	return fmt.Sprintf("%s: %v: %s", e.tool, e.err, e.output)
}

func (e commandError) Unwrap() error { return e.err }

type lastBytes struct {
	max int
	buf []byte
}

func (l *lastBytes) Write(p []byte) (int, error) {
	l.buf = append(l.buf, p...)
	if len(l.buf) > l.max {
		l.buf = l.buf[len(l.buf)-l.max:]
	}
	return len(p), nil
}

func (l *lastBytes) String() string {
	return string(bytes.TrimSpace(l.buf))
}
