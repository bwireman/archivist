package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/bwireman/archivist/internal/config"
	"github.com/bwireman/archivist/internal/critic"
	"github.com/bwireman/archivist/internal/store"
)

func main() {
	model := flag.String("model", "gemma4:e2b", "ollama instruct tag")
	report := flag.String("report", "internal/critic/report.md", "report path; remember reads the embedded copy of this file")
	negatives := flag.String("negatives", "internal/critic/negatives.jsonl", "lasting negatives jsonl")
	types := flag.String("types", "internal/critic/type-gold.jsonl", "labeled type hold-out jsonl")
	all := flag.Bool("all", false, "score every checkout in the home database")
	flag.Parse()
	if err := run(context.Background(), *model, *report, *negatives, *types, *all); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, model, reportPath, negativesPath, typesPath string, all bool) error {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	canon, err := config.Canonical(root)
	if err != nil {
		return err
	}
	ollama, err := readOllama(config.GlobalConfigPath())
	if err != nil {
		return err
	}
	base := ollama.ResolvedBaseURL()
	if strings.TrimSpace(model) == strings.TrimSpace(ollama.EmbedModel) {
		return fmt.Errorf("critic model %q is the embed model", model)
	}
	client := &critic.Client{
		BaseURL: base,
		Model:   model,
		HTTP:    &http.Client{Timeout: 3 * time.Minute},
		Prompt:  critic.PromptText(),
		Schema:  critic.SchemaJSON(),
	}
	ok, err := client.HasModel(ctx, model)
	if err != nil {
		return err
	}
	if !ok {
		if err := pull(ctx, base, model); err != nil {
			return err
		}
	}
	db, err := store.OpenReadOnly(config.StorePath(root))
	if err != nil {
		return err
	}
	defer db.Close()
	recs, err := db.AllRecords()
	if err != nil {
		return err
	}
	if !all {
		recs = critic.FilterCheckout(recs, canon)
	}
	items := critic.RecordsToItems(recs)
	if !all && len(items) == 0 {
		return fmt.Errorf("no current records for checkout %s (pass --all)", canon)
	}
	f, err := os.Open(negativesPath)
	if err != nil {
		return err
	}
	defer f.Close()
	negs, err := critic.LoadNegatives(f)
	if err != nil {
		return err
	}
	items = append(items, negs...)
	tf, err := os.Open(typesPath)
	if err != nil {
		return err
	}
	defer tf.Close()
	typeGold, err := critic.LoadTypeGold(tf)
	if err != nil {
		return err
	}
	if len(typeGold) == 0 {
		return fmt.Errorf("type-gold %s is empty", typesPath)
	}
	items = append(items, typeGold...)
	n := len(items)
	var i int
	client.Progress = func() {
		i++
		fmt.Fprintf(os.Stderr, "critic %d/%d\n", i, n)
	}
	return critic.Run(ctx, client, ollama.EmbedModel, items, reportPath)
}

func readOllama(path string) (config.OllamaConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return config.OllamaConfig{}, nil
		}
		return config.OllamaConfig{}, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return config.OllamaConfig{}, err
	}
	if _, ok := raw["ollama"]; ok {
		var cfg config.Config
		if err := json.Unmarshal(data, &cfg); err != nil {
			return config.OllamaConfig{}, err
		}
		return cfg.Ollama, nil
	}
	var ollama config.OllamaConfig
	if err := json.Unmarshal(data, &ollama); err != nil {
		return config.OllamaConfig{}, err
	}
	return ollama, nil
}

func pull(ctx context.Context, base, model string) error {
	cmd := exec.CommandContext(ctx, "ollama", "pull", model)
	cmd.Env = append(os.Environ(), "OLLAMA_HOST="+base)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.Stdout = io.Discard
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("ollama pull %s: %w: %s", model, err, strings.TrimSpace(stderr.String()))
	}
	return nil
}
