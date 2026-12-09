package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/alexlm78/compte/internal/auth"
	"github.com/alexlm78/compte/internal/config"
	"github.com/alexlm78/compte/internal/db"
	"github.com/alexlm78/compte/internal/store"
	"github.com/alexlm78/compte/migrations"
)

// resetPassword implements `compte reset-password <email>`. It runs offline
// against the database file (access to the machine is the authorization),
// prompts for the new password without echo, and revokes all sessions.
// Stop the server first, or at least expect it to keep running with old
// sessions until they are purged: the revoke happens in the shared DB.
func resetPassword(args []string) error {
	if len(args) != 1 {
		return errors.New("uso: compte reset-password <correo>")
	}
	email := strings.ToLower(strings.TrimSpace(args[0]))

	cfg := config.Load()
	database, err := db.Open(cfg.DBPath, migrations.FS)
	if err != nil {
		return err
	}
	defer database.Close()
	st := store.New(database)

	u, err := st.UserByEmail(email)
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("no existe el usuario %s", email)
	}
	if err != nil {
		return err
	}

	pw, err := readPassword("Nueva contraseña: ")
	if err != nil {
		return err
	}
	confirm, err := readPassword("Repite la contraseña: ")
	if err != nil {
		return err
	}
	if pw != confirm {
		return errors.New("las contraseñas no coinciden")
	}
	if err := auth.ValidateNewPassword(pw, "", u.Email); err != nil {
		return err
	}
	hash, err := auth.HashPassword(pw)
	if err != nil {
		return err
	}
	if err := st.ResetPassword(u.Email, hash); err != nil {
		return err
	}
	fmt.Printf("Contraseña de %s actualizada. Todas sus sesiones fueron cerradas.\n", u.Email)
	return nil
}

// readPassword reads without echo on a terminal; falls back to a plain line
// from stdin when piped (scripts, tests).
func readPassword(prompt string) (string, error) {
	fd := int(os.Stdin.Fd())
	if term.IsTerminal(fd) {
		fmt.Fprint(os.Stderr, prompt)
		b, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		return string(b), err
	}
	line, err := stdinReader.ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

var stdinReader = bufio.NewReader(os.Stdin)
