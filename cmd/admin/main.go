// Command admin holds instance administration commands.
//
//	admin bootstrap --email you@example.com --name "Your Name" [--org-name "My Team"]
//
// bootstrap creates the instance's org and its first admin. It fails if the
// instance already has an org.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/setup"
	"tiga-bot/pkg/util"
)

const usage = `usage: admin <command> [flags]

commands:
  bootstrap --email EMAIL --name NAME [--org-name ORG]
      create the instance's org and first admin user`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	switch os.Args[1] {
	case "bootstrap":
		if err := runBootstrap(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "bootstrap:", err)
			os.Exit(1)
		}
	case "-h", "--help", "help":
		fmt.Println(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s\n", os.Args[1], usage)
		os.Exit(2)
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

	user, org, err := setup.Bootstrap(database.DB, *email, *name, *orgName)
	if err != nil {
		return err
	}
	fmt.Printf("created team %q with admin %s; sign in at %s/login\n", org.Name, user.Email, os.Getenv("HOST"))
	return nil
}
