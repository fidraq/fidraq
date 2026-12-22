package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBarmanArgs(t *testing.T) {
	b := barman{s: backupSettings{Endpoint: "https://example.r2.cloudflarestorage.com"}, keyDir: t.TempDir()}
	args, err := b.args("wal-archive", "--zstd", "s3://b/", "fidraq-db", "pg_wal/1")
	require.NoError(t, err)
	require.Equal(t, []string{"--cloud-provider", "aws-s3", "--endpoint-url", "https://example.r2.cloudflarestorage.com", "--zstd", "s3://b/", "fidraq-db", "pg_wal/1"}, args)

	b.s.Endpoint = ""
	args, err = b.args("backup-list", "s3://b/", "fidraq-db")
	require.NoError(t, err)
	require.Equal(t, []string{"--cloud-provider", "aws-s3", "s3://b/", "fidraq-db"}, args, "Amazon S3 needs no endpoint")
}

func TestTheEncryptionKeyGoesInAPrivateFile(t *testing.T) {
	dir := t.TempDir()
	b := barman{s: backupSettings{EncryptionKey: "a2V5"}, keyDir: dir}
	args, err := b.args("backup", "s3://b/", "fidraq-db")
	require.NoError(t, err)
	require.Equal(t, []string{"--cloud-provider", "aws-s3", "--sse-customer-key", "file://" + b.keyFile(), "s3://b/", "fidraq-db"}, args)
	got, err := os.ReadFile(b.keyFile())
	require.NoError(t, err)
	require.Equal(t, "a2V5", string(got))
	info, err := os.Stat(b.keyFile())
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	b.s.EncryptionKey = "bmV3"
	_, err = b.args("wal-archive", "x")
	require.NoError(t, err)
	got, err = os.ReadFile(b.keyFile())
	require.NoError(t, err)
	require.Equal(t, "bmV3", string(got), "a changed key replaces the old file")
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1, "no half-written key files are left behind")

	args, err = b.args("check-wal-archive", "s3://b/", "fidraq-db")
	require.NoError(t, err)
	require.NotContains(t, args, "--sse-customer-key", "check-wal-archive does not take the key")
}

func TestBarmanGetsTheBucketKeyOnlyInItsEnvironment(t *testing.T) {
	b := barman{s: backupSettings{AccessKeyID: "id", SecretAccessKey: "secret"}, keyDir: t.TempDir()}
	cmd, err := b.command(context.Background(), "backup-list", "s3://b/", "fidraq-db")
	require.NoError(t, err)
	require.Equal(t, "barman-cloud-backup-list", filepath.Base(cmd.Path))
	require.Contains(t, cmd.Env, "AWS_ACCESS_KEY_ID=id")
	require.Contains(t, cmd.Env, "AWS_SECRET_ACCESS_KEY=secret")
	require.NotContains(t, cmd.Args, "secret")
}

func TestLastBytesKeepsTheEnd(t *testing.T) {
	l := &lastBytes{max: 6}
	_, _ = l.Write([]byte("hello "))
	_, _ = l.Write([]byte("world\n"))
	require.Equal(t, "world", l.String())
}
