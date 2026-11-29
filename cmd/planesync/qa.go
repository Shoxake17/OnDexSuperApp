package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ── qa ───────────────────────────────────────────────────────────────
//
//	planesync qa --file logs/shaddiy/<vaqt>/bugs.json
//
// Shaddiy QA agenti topgan muammolar -> Plane bug (ONDEXECOSY-518): imzo
// bo'yicha dublsiz; Done bo'lgani qaytsa qayta ochiladi; har biri Shaddiy
// epigi (508) ostida.

// qaBug — `internal/shaddiy.Bug` JSON shakli.
type qaBug struct {
	App      string   `json:"app"`
	Kind     string   `json:"kind"`
	Title    string   `json:"title"`
	Path     []string `json:"path"`
	Details  []string `json:"details"`
	Shot     string   `json:"screenshot"`
	Severity string   `json:"severity"`
}

// qaSig — bir xil muammo (ilova + tur + sarlavha + yo'l) bitta vazifa.
func qaSig(b qaBug) string {
	key := strings.Join([]string{b.App, b.Kind, normalize(b.Title), strings.Join(b.Path, ">")}, "|")
	h := sha256.Sum256([]byte(key))
	return hex.EncodeToString(h[:6])
}

func qaPriority(sev string) string {
	switch sev {
	case "urgent", "high", "medium", "low":
		return sev
	}
	return "medium"
}

func runQA(ctx context.Context, p *Plane, args []string) error {
	fs := flag.NewFlagSet("qa", flag.ExitOnError)
	file := fs.String("file", "", "Shaddiy bugs.json")
	home, _ := os.UserHomeDir()
	statePath := fs.String("state", filepath.Join(home, ".shaddiy", "plane-state.json"), "imzo -> vazifa xaritasi")
	parent := fs.Int("parent", 508, "Shaddiy epigi")
	_ = fs.Parse(args)
	if *file == "" {
		return errors.New("--file kerak")
	}
	b, err := os.ReadFile(filepath.Clean(*file)) // #nosec G304 G703 -- operator bergan yo'l
	if err != nil {
		return err
	}
	var bugs []qaBug
	if err := json.Unmarshal(b, &bugs); err != nil {
		return fmt.Errorf("%s: %w", *file, err)
	}
	if len(bugs) == 0 {
		log.Print("muammo yo'q")
		return nil
	}
	state := map[string]errState{}
	if b, err := os.ReadFile(filepath.Clean(*statePath)); err == nil { // #nosec G304 G703
		_ = json.Unmarshal(b, &state)
	}
	if err := p.Load(ctx); err != nil {
		return err
	}
	parentIssue, _ := p.StateOf(*parent)
	label := p.LabelID(ctx, "qa")
	seen := map[string]bool{}
	for _, bug := range bugs {
		sig := qaSig(bug)
		if seen[sig] {
			continue
		}
		seen[sig] = true
		st, err := applyQA(ctx, p, bug, sig, state[sig], parentIssue.ID, label)
		if err != nil {
			log.Printf("ogohlantirish: %s: %v", sig, err)
			continue
		}
		state[sig] = st
	}
	out, _ := json.MarshalIndent(state, "", "  ")
	if err := os.MkdirAll(filepath.Dir(*statePath), 0o700); err != nil {
		return err
	}
	return os.WriteFile(*statePath, out, 0o600)
}

func applyQA(ctx context.Context, p *Plane, b qaBug, sig string, prev errState, parentID, label string) (errState, error) {
	today := time.Now().UTC().Format("2006-01-02")
	body := fmt.Sprintf("<p><b>Shaddiy QA</b> topdi (%s). Ilova: <b>%s</b>, tur: %s. Imzo: <code>%s</code>.</p>"+
		"<p>Yo'l: %s</p>", today, html.EscapeString(b.App), html.EscapeString(b.Kind), sig,
		html.EscapeString(strings.Join(b.Path, " › ")))
	if len(b.Details) > 0 {
		body += "<pre>" + html.EscapeString(Mask(strings.Join(b.Details, "\n"))) + "</pre>"
	}
	if b.Shot != "" {
		body += "<p>Skrinshot (egasining kompyuterida): <code>" + html.EscapeString(b.Shot) + "</code></p>"
	}
	i, st := p.StateOf(prev.Seq)
	if prev.Seq == 0 || st == "" {
		var labels []string
		if label != "" {
			labels = []string{label}
		}
		ni, err := p.CreateChild(ctx, "[Shaddiy QA] "+b.App+": "+truncate(b.Title, 120), body, "Todo",
			qaPriority(b.Severity), labels, parentID)
		if err != nil {
			return prev, err
		}
		log.Printf("yangi bug ONDEXECOSY-%d: %s", ni.Seq, b.Title)
		return errState{Seq: ni.Seq, LastNote: today, Total: 1}, nil
	}
	prev.Total++
	switch {
	case st == "Cancelled":
		return prev, nil
	case st == "Done":
		if err := p.SetState(ctx, i, "Todo"); err != nil {
			return prev, err
		}
		prev.LastNote = today
		return prev, p.Comment(ctx, i, "<p>Shaddiy QA: muammo QAYTDI — avtomatik qayta ochildi.</p>"+body)
	case prev.LastNote != today:
		prev.LastNote = today
		return prev, p.Comment(ctx, i, fmt.Sprintf("<p>Shaddiy QA: hali ham bor (jami %d marta).</p>", prev.Total))
	}
	return prev, nil
}
