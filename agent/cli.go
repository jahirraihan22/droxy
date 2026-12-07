package agent

import (
	"fmt"
	"os"
	"strconv"
	"text/tabwriter"
	"time"
)

// RunCLI handles management subcommands. It returns false if args is not a subcommand.
//
//	droxy fingerprint
//	droxy issue-client <name> [days]   (PEM bundle on stdout, status on stderr)
//	droxy list-clients
//	droxy revoke-client <name>
func RunCLI(args []string) bool {
	if len(args) == 0 {
		return false
	}
	s := LoadSettings()
	die := func(err error) bool { fmt.Fprintln(os.Stderr, "error:", err); os.Exit(1); return true }
	switch args[0] {
	case "fingerprint":
		_, fp, err := LoadOrCreateCert(s)
		if err != nil {
			return die(err)
		}
		fmt.Println(fp)
	case "issue-client":
		if len(args) < 2 {
			return die(fmt.Errorf("usage: issue-client <name> [days]"))
		}
		days := 365
		if len(args) > 2 {
			n, err := strconv.Atoi(args[2])
			if err != nil {
				return die(fmt.Errorf("days must be a number"))
			}
			days = n
		}
		b, err := IssueClient(s, args[1], days)
		if err != nil {
			return die(err)
		}
		os.Stdout.Write(b)
		fmt.Fprintf(os.Stderr, "issued client %q (valid %d days). Import the PEM bundle above in the desktop app; the private key is shown only once.\n", args[1], days)
	case "list-clients":
		recs, err := loadClients(s.DataDir)
		if err != nil {
			return die(err)
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "NAME\tSTATUS\tISSUED\tEXPIRES")
		for _, r := range recs {
			st := "active"
			if r.Revoked {
				st = "revoked"
			} else if time.Now().After(r.Expires) {
				st = "expired"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", r.Name, st, r.Issued.Format("2006-01-02"), r.Expires.Format("2006-01-02"))
		}
		w.Flush()
	case "revoke-client":
		if len(args) < 2 {
			return die(fmt.Errorf("usage: revoke-client <name>"))
		}
		if err := RevokeClient(s, args[1]); err != nil {
			return die(err)
		}
		fmt.Printf("revoked %q (effective immediately)\n", args[1])
	default:
		return false
	}
	return true
}
