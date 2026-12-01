package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/store"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "migrate error: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		action     = flag.String("action", "up", "migration action: up, down, status")
		dsnFlag    = flag.String("dsn", "", "PostgreSQL DSN (overrides GATEWAY_POSTGRES_DSN and config file)")
		configPath = flag.String("config", os.Getenv("GATEWAY_CONFIG_FILE"), "optional YAML config file path")
	)
	flag.Parse()

	dsn, err := resolveDSN(*dsnFlag, *configPath)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	switch strings.ToLower(strings.TrimSpace(*action)) {
	case "up":
		results, err := store.MigrateUp(ctx, dsn)
		if err != nil {
			return err
		}
		if len(results) == 0 {
			fmt.Println("migrations up to date (0 applied)")
			return nil
		}
		for _, r := range results {
			fmt.Printf("applied %s (%s)\n", r.Source.Path, r.Duration)
		}
	case "down":
		res, err := store.MigrateDown(ctx, dsn)
		if err != nil {
			return err
		}
		if res == nil {
			fmt.Println("no migrations to roll back")
			return nil
		}
		fmt.Printf("rolled back %s (%s)\n", res.Source.Path, res.Duration)
	case "status":
		statuses, err := store.MigrateStatus(ctx, dsn)
		if err != nil {
			return err
		}
		for _, s := range statuses {
			fmt.Printf("%d\t%s\t%s\n", s.Source.Version, s.State, s.Source.Path)
		}
	default:
		return fmt.Errorf("unsupported action %q (want up|down|status)", *action)
	}
	return nil
}

func resolveDSN(flagDSN, configPath string) (string, error) {
	if dsn := strings.TrimSpace(flagDSN); dsn != "" {
		return dsn, nil
	}
	if dsn := strings.TrimSpace(os.Getenv("GATEWAY_POSTGRES_DSN")); dsn != "" {
		return dsn, nil
	}
	if strings.TrimSpace(configPath) != "" {
		data, err := os.ReadFile(configPath)
		if err != nil {
			return "", fmt.Errorf("read config %q: %w", configPath, err)
		}
		var partial struct {
			Postgres struct {
				DSN string `yaml:"dsn"`
			} `yaml:"postgres"`
		}
		if err := yaml.Unmarshal(data, &partial); err != nil {
			return "", fmt.Errorf("parse config %q: %w", configPath, err)
		}
		if dsn := strings.TrimSpace(partial.Postgres.DSN); dsn != "" {
			return dsn, nil
		}
	}
	return "", fmt.Errorf("postgres DSN is required via -dsn, GATEWAY_POSTGRES_DSN, or config file")
}
