package main

import (
	"errors"
	"flag"
	"fmt"
	"os"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/setup"
	"tiga-bot/pkg/util"
)

// Instance administration commands:
//
//	server admin bootstrap --email you@example.com --name "Your Name" [--org-name "My Team"]
//
//	server admin backup /path/to/copy.db
//
// bootstrap creates the instance's org and its first admin. It fails if the
// instance already has an org. backup writes a consistent copy of the database
// and is safe while the server is running.
const adminUsage = `usage: server admin <command> [flags]

commands:
  bootstrap --email EMAIL --name NAME [--org-name ORG]
      create the instance's org and first admin user
  backup PATH
      write a copy of the database to PATH (must not exist); safe while the
      server is running`

// runAdmin runs one admin command and returns the process exit code.
func runAdmin(args []string) int {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, adminUsage)
		return 2
	}
	switch args[0] {
	case "bootstrap":
		if err := runBootstrap(args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, "bootstrap:", err)
			return 1
		}
		return 0
	case "backup":
		if err := runBackup(args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, "backup:", err)
			return 1
		}
		return 0
	case "-h", "--help", "help":
		fmt.Println(adminUsage)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s\n", args[0], adminUsage)
		return 2
	}
}

func runBootstrap(args []string) error {
	fs := flag.NewFlagSet("bootstrap", flag.ContinueOnError)
	email := fs.String("email", "", "admin email address (required)")
	name := fs.String("name", "", "admin display name (required)")
	orgName := fs.String("org-name", "My Team", "team name")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *email == "" || *name == "" {
		fs.Usage()
		return errors.New("--email and --name are required")
	}

	util.LoadENV()
	database.ConnectDB()
	// The command may run before the instance has ever started.
	if err := model.AutoMigrate(database.DB); err != nil {
		return fmt.Errorf("database migration: %w", err)
	}

	user, org, err := setup.Bootstrap(database.DB, *email, *name, *orgName)
	if err != nil {
		return err
	}
	fmt.Printf("created team %q with admin %s; sign in at %s/login\n", org.Name, user.Email, os.Getenv("HOST"))
	return nil
}

func runBackup(args []string) error {
	if len(args) != 1 || args[0] == "" {
		return errors.New("usage: server admin backup PATH")
	}
	util.LoadENV()
	// Opening would create an empty database here and "back up" nothing.
	if _, err := os.Stat(database.DataFilePath()); err != nil {
		return fmt.Errorf("no database at %s (is TIGA_DATA_DIR set?)", database.DataFilePath())
	}
	database.ConnectDB()
	defer database.Close()
	if err := database.Backup(database.DB, args[0]); err != nil {
		return err
	}
	fmt.Printf("database copied to %s\n", args[0])
	return nil
}
