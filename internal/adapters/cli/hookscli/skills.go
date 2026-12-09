package hookscli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"hypercompact/internal/adapters/cli/cliargs"
	"hypercompact/internal/adapters/protocol/mcp"
	"hypercompact/internal/adapters/storage/skillsfs"
	"hypercompact/internal/domain/skills"
)

const skillsHelp = `hypercomp skills — modular skill tree index, search, lazy loader, vault, and MCP server

Usage:
  hypercomp skills sync [--roots CSV] [--db PATH] [--json]
  hypercomp skills list [--roots CSV] [--db PATH] [--json]
  hypercomp skills search <query> [--limit N] [--roots CSV] [--db PATH] [--json]
  hypercomp skills tree <skill> [--roots CSV] [--db PATH] [--json]
  hypercomp skills open <skill> [--nodes CSV] [--max-tokens N] [--roots CSV] [--db PATH] [--json]
  hypercomp skills mcp [--roots CSV] [--db PATH] [--evidence-workspace ABS_DIR]
  hypercomp skills vault [--roots CSV] [--keep CSV] [--vault-dir PATH] [--dry-run]
  hypercomp skills unvault [--vault-dir PATH]
`

type fsSkillService struct {
	dbPath string
	roots  []string
}

func (s fsSkillService) Search(query string, limit int) ([]skills.SearchHit, error) {
	idx, err := skillsfs.LoadOrSync(s.dbPath, s.roots)
	if err != nil {
		return nil, err
	}
	return skills.Search(idx, query, limit), nil
}

func (s fsSkillService) Open(skill string, nodes []string, maxTokens int) (skills.OpenResult, error) {
	idx, err := skillsfs.LoadOrSync(s.dbPath, s.roots)
	if err != nil {
		return skills.OpenResult{}, err
	}
	return skills.OpenNodes(idx, skill, nodes, maxTokens)
}

func skillsCmd(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		_, err := io.WriteString(out, skillsHelp)
		return err
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "sync":
		return skillsSyncCmd(rest, out)
	case "list":
		return skillsListCmd(rest, out)
	case "search":
		return skillsSearchCmd(rest, out)
	case "tree":
		return skillsTreeCmd(rest, out)
	case "open":
		return skillsOpenCmd(rest, out)
	case "mcp":
		return skillsMCPCmd(ctx, rest, in, out)
	case "vault":
		return skillsVaultCmd(rest, out)
	case "unvault":
		return skillsUnvaultCmd(rest, out)
	default:
		return fmt.Errorf("unknown skills subcommand %q; see hypercomp skills --help", sub)
	}
}

func skillsSyncCmd(args []string, out io.Writer) error {
	f := flag.NewFlagSet("skills sync", flag.ContinueOnError)
	rootsCSV := f.String("roots", "", "comma-separated skill root directories")
	dbPath := f.String("db", "", "skill index path")
	asJSON := f.Bool("json", false, "output JSON")
	if err := f.Parse(args); err != nil {
		return err
	}
	idx, st, err := skillsfs.Sync(*dbPath, splitCSV(*rootsCSV))
	if err != nil {
		return err
	}
	if *asJSON {
		return json.NewEncoder(out).Encode(map[string]any{
			"stats":      st,
			"updated_at": idx.UpdatedAt,
		})
	}
	_, err = fmt.Fprintf(out, "Synced %d skills (added=%d, updated=%d, reused=%d, removed=%d)\n",
		st.Total, st.Added, st.Updated, st.Reused, st.Removed)
	return err
}

func skillsListCmd(args []string, out io.Writer) error {
	f := flag.NewFlagSet("skills list", flag.ContinueOnError)
	rootsCSV := f.String("roots", "", "comma-separated skill root directories")
	dbPath := f.String("db", "", "skill index path")
	asJSON := f.Bool("json", false, "output JSON")
	if err := f.Parse(args); err != nil {
		return err
	}
	idx, err := skillsfs.LoadOrSync(*dbPath, splitCSV(*rootsCSV))
	if err != nil {
		return err
	}
	if *asJSON {
		return json.NewEncoder(out).Encode(idx.Skills)
	}
	if len(idx.Skills) == 0 {
		_, err = io.WriteString(out, "No skills indexed.\n")
		return err
	}
	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tNAME\tNODES\tTOKENS\tSOURCE")
	for _, s := range idx.Skills {
		fmt.Fprintf(tw, "%s\t%s\t%d\t%d\t%s\n", s.ID, s.Name, len(s.Nodes), s.TotalTokens, s.SourcePath)
	}
	return tw.Flush()
}

func skillsSearchCmd(args []string, out io.Writer) error {
	pos, flagArgs := cliargs.SplitPositionalAndFlags(args, map[string]bool{
		"--limit": true, "--roots": true, "--db": true,
	})
	f := flag.NewFlagSet("skills search", flag.ContinueOnError)
	limit := f.Int("limit", 5, "max results")
	rootsCSV := f.String("roots", "", "comma-separated skill root directories")
	dbPath := f.String("db", "", "skill index path")
	asJSON := f.Bool("json", false, "output JSON")
	if err := f.Parse(flagArgs); err != nil {
		return err
	}
	pos = append(pos, f.Args()...)
	query := strings.Join(pos, " ")

	idx, err := skillsfs.LoadOrSync(*dbPath, splitCSV(*rootsCSV))
	if err != nil {
		return err
	}
	hits := skills.Search(idx, query, *limit)
	if *asJSON {
		return json.NewEncoder(out).Encode(hits)
	}
	_, err = fmt.Fprintln(out, skills.FormatSearchText(hits))
	return err
}

func skillsTreeCmd(args []string, out io.Writer) error {
	pos, flagArgs := cliargs.SplitPositionalAndFlags(args, map[string]bool{
		"--roots": true, "--db": true,
	})
	f := flag.NewFlagSet("skills tree", flag.ContinueOnError)
	rootsCSV := f.String("roots", "", "comma-separated skill root directories")
	dbPath := f.String("db", "", "skill index path")
	asJSON := f.Bool("json", false, "output JSON")
	if err := f.Parse(flagArgs); err != nil {
		return err
	}
	pos = append(pos, f.Args()...)
	if len(pos) == 0 {
		return fmt.Errorf("usage: hypercomp skills tree <skill>")
	}

	idx, err := skillsfs.LoadOrSync(*dbPath, splitCSV(*rootsCSV))
	if err != nil {
		return err
	}
	doc, ok := skills.FindSkill(idx, pos[0])
	if !ok {
		return fmt.Errorf("skill %q not found", pos[0])
	}
	if *asJSON {
		return json.NewEncoder(out).Encode(doc)
	}
	_, err = fmt.Fprintln(out, skills.FormatTreeText(doc))
	return err
}

func skillsOpenCmd(args []string, out io.Writer) error {
	pos, flagArgs := cliargs.SplitPositionalAndFlags(args, map[string]bool{
		"--nodes": true, "--max-tokens": true, "--roots": true, "--db": true,
	})
	f := flag.NewFlagSet("skills open", flag.ContinueOnError)
	nodesCSV := f.String("nodes", "", "comma-separated node IDs")
	maxTokens := f.Int("max-tokens", 0, "optional token budget across loaded nodes")
	rootsCSV := f.String("roots", "", "comma-separated skill root directories")
	dbPath := f.String("db", "", "skill index path")
	asJSON := f.Bool("json", false, "output JSON")
	if err := f.Parse(flagArgs); err != nil {
		return err
	}
	pos = append(pos, f.Args()...)
	if len(pos) == 0 {
		return fmt.Errorf("usage: hypercomp skills open <skill> [--nodes CSV]")
	}

	idx, err := skillsfs.LoadOrSync(*dbPath, splitCSV(*rootsCSV))
	if err != nil {
		return err
	}
	res, err := skills.OpenNodes(idx, pos[0], splitCSV(*nodesCSV), *maxTokens)
	if err != nil {
		return err
	}
	if *asJSON {
		return json.NewEncoder(out).Encode(res)
	}
	_, err = fmt.Fprintln(out, skills.FormatOpenText(res))
	return err
}

func skillsMCPCmd(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	f := flag.NewFlagSet("skills mcp", flag.ContinueOnError)
	rootsCSV := f.String("roots", "", "comma-separated skill root directories")
	dbPath := f.String("db", "", "skill index path")
	workspace := f.String("evidence-workspace", "", "absolute workspace directory for artifact evidence")
	if err := f.Parse(args); err != nil {
		return err
	}
	svc := fsSkillService{
		dbPath: *dbPath,
		roots:  splitCSV(*rootsCSV),
	}
	var reader mcp.OriginalReader
	if *workspace != "" {
		if !filepath.IsAbs(*workspace) {
			return fmt.Errorf("--evidence-workspace requires an absolute directory")
		}
		dir, err := filepath.EvalSymlinks(*workspace)
		if err != nil {
			return err
		}
		info, err := os.Stat(dir)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("--evidence-workspace requires a directory")
		}
		reader = func(ref, sid, agent string) (string, error) {
			return readWorkspaceOriginal(dir, ref, sid, agent)
		}
	}
	return mcp.ServeStdio(ctx, in, out, svc, reader)
}

func skillsVaultCmd(args []string, out io.Writer) error {
	f := flag.NewFlagSet("skills vault", flag.ContinueOnError)
	rootsCSV := f.String("roots", "", "comma-separated skill root directories")
	keepCSV := f.String("keep", "", "comma-separated skill names to keep in place")
	vaultDir := f.String("vault-dir", "", "vault directory")
	dryRun := f.Bool("dry-run", false, "preview moves without modifying disk")
	if err := f.Parse(args); err != nil {
		return err
	}
	rep, err := skillsfs.Vault(*vaultDir, splitCSV(*rootsCSV), splitCSV(*keepCSV), *dryRun)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(rep)
}

func skillsUnvaultCmd(args []string, out io.Writer) error {
	f := flag.NewFlagSet("skills unvault", flag.ContinueOnError)
	vaultDir := f.String("vault-dir", "", "vault directory")
	if err := f.Parse(args); err != nil {
		return err
	}
	rep, err := skillsfs.Unvault(*vaultDir)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(rep)
}

func splitCSV(csv string) []string {
	if strings.TrimSpace(csv) == "" {
		return nil
	}
	parts := strings.Split(csv, ",")
	var out []string
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}
