package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"tianguan/internal/config"
	"tianguan/internal/host"
	"tianguan/internal/secrets"
	"tianguan/internal/skill"
	"tianguan/internal/storage"
	"tianguan/internal/workflow"
)

type checkResult struct {
	Name    string `json:"name"`
	OK      bool   `json:"ok"`
	Detail  string `json:"detail"`
	FixHint string `json:"fix_hint,omitempty"`
}

func doctorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check the local environment and data directory",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			checks := runDoctorChecks()
			allOK := true
			for _, c := range checks {
				if !c.OK {
					allOK = false
				}
			}

			if format(FormatText) == FormatJSON {
				writeJSON(map[string]any{"ok": allOK, "checks": checks})
			} else {
				for _, c := range checks {
					mark := "ok  "
					if !c.OK {
						mark = "FAIL"
					}
					fmt.Printf("[%s] %-24s %s\n", mark, c.Name, c.Detail)
					if c.FixHint != "" {
						fmt.Printf("       → %s\n", c.FixHint)
					}
				}
			}
			if !allOK {
				fatal(ExitError, "doctor: some checks failed")
			}
			return nil
		},
	}
}

func runDoctorChecks() []checkResult {
	var checks []checkResult

	// 1. home resolvable + skeleton writable
	paths, err := config.Resolve()
	if err != nil {
		return []checkResult{{Name: "home", OK: false, Detail: err.Error()}}
	}
	if err := paths.EnsureDirs(); err != nil {
		checks = append(checks, checkResult{
			Name: "home", OK: false, Detail: err.Error(),
			FixHint: "check permissions on " + paths.Home,
		})
		return checks
	}
	checks = append(checks, checkResult{Name: "home", OK: true, Detail: paths.Home})

	// 2. config.json valid (created with defaults when absent)
	var cfg config.Config
	if cfg, err = config.Load(paths.Config); err != nil {
		checks = append(checks, checkResult{
			Name: "config", OK: false, Detail: err.Error(),
			FixHint: "fix or delete " + paths.Config,
		})
	} else {
		checks = append(checks, checkResult{Name: "config", OK: true, Detail: paths.Config})
	}

	// 3. secrets store + permissions
	var secretStore *secrets.Store
	if err := secrets.PermError(paths.Secrets); err != nil {
		checks = append(checks, checkResult{
			Name: "secrets", OK: false, Detail: err.Error(),
			FixHint: "chmod 600 " + paths.Secrets,
		})
	} else if opened, err := secrets.Open(paths.Secrets); err != nil {
		checks = append(checks, checkResult{
			Name: "secrets", OK: false, Detail: err.Error(),
		})
	} else {
		secretStore = opened
		checks = append(checks, checkResult{Name: "secrets", OK: true, Detail: paths.Secrets})
	}

	// 4. sqlite open + migrations
	db, err := storage.Open(paths.Database)
	if err != nil {
		checks = append(checks, checkResult{
			Name: "database", OK: false, Detail: err.Error(),
		})
	} else {
		var version int
		row := db.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM schema_migrations`)
		_ = row.Scan(&version)
		db.Close()
		checks = append(checks, checkResult{
			Name:   "database",
			OK:     true,
			Detail: fmt.Sprintf("%s (schema v%d)", filepath.Base(paths.Database), version),
		})
	}

	// 5. writable outputs directory
	probe := filepath.Join(paths.Outputs, ".doctor-probe")
	if err := os.WriteFile(probe, []byte("ok"), 0o600); err != nil {
		checks = append(checks, checkResult{
			Name: "outputs", OK: false, Detail: err.Error(),
		})
	} else {
		os.Remove(probe)
		checks = append(checks, checkResult{Name: "outputs", OK: true, Detail: paths.Outputs})
	}

	// 6. workflow definitions parse/validate
	if registry, err := workflow.Load(paths.Workflows, "."); err != nil {
		checks = append(checks, checkResult{
			Name: "workflows", OK: false, Detail: err.Error(),
			FixHint: "fix the reported workflow.json or move it out of " + paths.Workflows,
		})
	} else {
		checks = append(checks, checkResult{
			Name: "workflows", OK: true, Detail: fmt.Sprintf("%d workflow definitions", len(registry.List())),
		})
	}

	if err := skill.InstallBuiltins(paths.Skills); err != nil {
		checks = append(checks, checkResult{Name: "skills", OK: false, Detail: err.Error()})
	} else if status, err := skill.NewRegistry(paths.Skills, ".").Status(); err != nil {
		checks = append(checks, checkResult{Name: "skills", OK: false, Detail: err.Error()})
	} else {
		skillsCheck := checkResult{Name: "skills", OK: true, Detail: fmt.Sprintf("%d skills (%d invalid, %d missing dependencies)", status.Total, status.Invalid, status.Missing)}
		if status.Invalid > 0 || status.Missing > 0 {
			skillsCheck.OK = false
			skillsCheck.FixHint = "run tianguan skill status for details"
		}
		checks = append(checks, skillsCheck)
	}

	// 7. threat-intel provider configuration. Absence is not a failure: the
	// fast path still works and returns unknown, but a configured provider with
	// a missing secret is a real misconfiguration.
	configured := len(cfg.Intel.Providers)
	active := 0
	missing := []string{}
	for name, providerCfg := range cfg.Intel.Providers {
		key := providerCfg.APIKey
		if key == "" {
			missing = append(missing, name+": no api_key")
			continue
		}
		if strings.HasPrefix(key, secrets.RefPrefix) {
			if secretStore == nil {
				missing = append(missing, name+": secrets unavailable")
				continue
			}
			if _, ok := secretStore.Resolve(key); !ok {
				missing = append(missing, name+": missing "+key)
				continue
			}
		}
		active++
	}
	intelCheck := checkResult{Name: "intel", OK: true, Detail: fmt.Sprintf("%d/%d intel providers active", active, configured)}
	if len(missing) > 0 {
		intelCheck.OK = false
		intelCheck.Detail = strings.Join(missing, "; ")
		intelCheck.FixHint = "set the referenced key with tianguan secret set, or remove the provider from config.json"
	}
	checks = append(checks, intelCheck)

	inventory, err := host.OpenInventory(paths.Hosts)
	if err != nil {
		checks = append(checks, checkResult{
			Name: "hosts", OK: false, Detail: err.Error(),
			FixHint: "fix or move aside " + paths.Hosts,
		})
		return checks
	}
	hosts, err := inventory.List()
	if err != nil {
		checks = append(checks, checkResult{Name: "hosts", OK: false, Detail: err.Error()})
		return checks
	}
	hostMissing := []string{}
	for _, item := range hosts {
		for _, ref := range []string{item.Auth.SecretRef, item.Auth.PassphraseSecretRef} {
			if ref == "" {
				continue
			}
			if secretStore == nil {
				hostMissing = append(hostMissing, item.Name+": secrets unavailable")
				continue
			}
			if _, ok := secretStore.Resolve(ref); !ok {
				hostMissing = append(hostMissing, item.Name+": missing "+ref)
			}
		}
	}
	hostCheck := checkResult{Name: "hosts", OK: true, Detail: fmt.Sprintf("%d ssh hosts, concurrency=%d", len(hosts), cfg.SSH.GlobalConcurrency)}
	if len(hostMissing) > 0 {
		hostCheck.OK = false
		hostCheck.Detail = strings.Join(hostMissing, "; ")
		hostCheck.FixHint = "set referenced host secrets with tianguan secret set, or update " + paths.Hosts
	}
	checks = append(checks, hostCheck)

	return checks
}
