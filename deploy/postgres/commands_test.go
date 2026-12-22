package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

func exitWith(t *testing.T, code int) error {
	err := exec.Command("sh", "-c", fmt.Sprintf("exit %d", code)).Run()
	require.Error(t, err)
	return commandError{tool: "barman-cloud-wal-restore", err: err}
}

func TestOnlyAMissingLogFileEndsARestore(t *testing.T) {
	require.NoError(t, restoreExit(nil))
	require.Equal(t, exitStatus(1), restoreExit(exitWith(t, 1)), "Postgres reads 1 as the end of the log and finishes the restore")
	for _, code := range []int{2, 3, 4} {
		require.Equal(t, exitStatus(255), restoreExit(exitWith(t, code)), "a network or other error must stop Postgres, not end the restore early (barman exit %d)", code)
	}
	require.Equal(t, exitStatus(255), restoreExit(errors.New("set BACKUP_DESTINATION in .env")), "bad settings stop the restore too")
}

const testDSN = "postgres://test_user:test_password@localhost:5433/test_khazina?sslmode=disable"

func TestTheAppRoleIsNoSuperuserAndOwnsItsDatabase(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, testDSN)
	require.NoError(t, err, "the test database runs with mise run test:db")
	defer closeConn(admin)
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	role, database := "app_"+suffix, "app_db_"+suffix
	password := `it's a "quoted" pass\word`
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+pgx.Identifier{database}.Sanitize())
		_, _ = admin.Exec(context.Background(), "DROP ROLE IF EXISTS "+pgx.Identifier{role}.Sanitize())
	})

	require.NoError(t, createRole(ctx, admin, role, database, password))

	var super, createdb, createrole bool
	require.NoError(t, admin.QueryRow(ctx, "SELECT rolsuper, rolcreatedb, rolcreaterole FROM pg_roles WHERE rolname = $1", role).Scan(&super, &createdb, &createrole))
	require.False(t, super)
	require.False(t, createdb)
	require.False(t, createrole)
	var owner string
	require.NoError(t, admin.QueryRow(ctx, "SELECT pg_get_userbyid(datdba) FROM pg_database WHERE datname = $1", database).Scan(&owner))
	require.Equal(t, role, owner)

	cfg, err := pgx.ParseConfig(testDSN)
	require.NoError(t, err)
	cfg.User, cfg.Password, cfg.Database = role, password, database
	app, err := pgx.ConnectConfig(ctx, cfg)
	require.NoError(t, err, "the role signs in with the password exactly as given")
	defer closeConn(app)
	_, err = app.Exec(ctx, "CREATE SCHEMA payments")
	require.NoError(t, err, "it can make its own schemas, as khazina's migrations do")
}
