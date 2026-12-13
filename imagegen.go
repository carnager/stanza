package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// "/image" generates a picture from one of the user's image skills: a folder
// in ~/Skills holding SKILL.md (frontmatter + instructions) and reference
// images. Instructions and prompt become one prompt, the images go along as
// references.

type ImageSkill struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Images      []string `json:"images"`
	text        string
}

var imageExts = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".webp": true}

func imageSkillsDir() string {
	if d := os.Getenv("STANZA_SKILLS_DIR"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Skills")
}

var frontRe = regexp.MustCompile(`(?s)^---\s*\n(.*?)\n---\s*\n?(.*)$`)

func parseImageSkill(dir string) (ImageSkill, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		return ImageSkill{}, err
	}
	s := ImageSkill{ID: filepath.Base(dir), Name: filepath.Base(dir), text: strings.TrimSpace(string(raw))}
	if m := frontRe.FindStringSubmatch(string(raw)); m != nil {
		s.text = strings.TrimSpace(m[2])
		key := ""
		var desc []string
		for _, line := range strings.Split(m[1], "\n") {
			if k, v, ok := strings.Cut(line, ":"); ok && k != "" && !strings.HasPrefix(k, " ") && !strings.HasPrefix(k, "\t") {
				key, v = strings.TrimSpace(k), strings.TrimSpace(v)
				switch key {
				case "name":
					if v = strings.Trim(v, `"'`); v != "" {
						s.Name = v
					}
				case "description":
					if v != "" && !strings.HasPrefix(v, "|") && !strings.HasPrefix(v, ">") {
						desc = append(desc, strings.Trim(v, `"'`))
					}
				}
				continue
			}
			if key == "description" {
				desc = append(desc, strings.TrimSpace(line))
			}
		}
		s.Description = strings.Join(strings.Fields(strings.Join(desc, " ")), " ")
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !e.IsDir() && imageExts[strings.ToLower(filepath.Ext(e.Name()))] {
			s.Images = append(s.Images, e.Name())
		}
	}
	sort.Strings(s.Images)
	return s, nil
}

func listImageSkills() []ImageSkill {
	root := imageSkillsDir()
	entries, _ := os.ReadDir(root)
	var out []ImageSkill
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if s, err := parseImageSkill(filepath.Join(root, e.Name())); err == nil {
			out = append(out, s)
		}
	}
	return out
}

func imagePrompt(s ImageSkill, prompt string) string {
	refs := ""
	if len(s.Images) > 0 {
		refs = "\n\nThe attached images (" + strings.Join(s.Images, ", ") +
			") are the reference material (the \"knowledge\" images) for this style and these characters."
	}
	return s.text + refs + "\n\n---\n\nRequest:\n" + prompt
}

// imageKey reads a key from the environment, else from ~/.config/stanza/<file>,
// since a desktop launch usually doesn't see the shell's variables.
func imageKey(file string, envs ...string) string {
	for _, e := range envs {
		if v := strings.TrimSpace(os.Getenv(e)); v != "" {
			return v
		}
	}
	if dir, err := os.UserConfigDir(); err == nil {
		if b, err := os.ReadFile(filepath.Join(dir, "stanza", file)); err == nil {
			return strings.TrimSpace(string(b))
		}
	}
	return ""
}

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

var imageClient = &http.Client{Timeout: 5 * time.Minute}

func postJSON(req *http.Request, out any) error {
	res, err := imageClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode/100 != 2 {
		var e struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(body, &e) == nil && e.Error.Message != "" {
			return errors.New(e.Error.Message)
		}
		return fmt.Errorf("HTTP %d: %.300s", res.StatusCode, body)
	}
	return json.Unmarshal(body, out)
}

func imageMime(name string) string {
	if m := mime.TypeByExtension(strings.ToLower(filepath.Ext(name))); m != "" {
		return m
	}
	return "image/jpeg"
}

func generateGoogle(ctx context.Context, prompt string, dir string, images []string) ([]byte, error) {
	key := imageKey("gemini.key", "GEMINI_API_KEY", "GOOGLE_API_KEY")
	if key == "" {
		return nil, errors.New("no Google key: set GEMINI_API_KEY or put it in ~/.config/stanza/gemini.key")
	}
	parts := []map[string]any{{"text": prompt}}
	for _, n := range images {
		b, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil {
			return nil, err
		}
		parts = append(parts, map[string]any{"inline_data": map[string]string{
			"mime_type": imageMime(n), "data": base64.StdEncoding.EncodeToString(b)}})
	}
	body, _ := json.Marshal(map[string]any{
		"contents":         []any{map[string]any{"parts": parts}},
		"generationConfig": map[string]any{"responseModalities": []string{"TEXT", "IMAGE"}},
	})
	model := envOr("STANZA_GOOGLE_IMAGE_MODEL", "gemini-3.1-flash-image")
	req, _ := http.NewRequestWithContext(ctx, "POST", "https://generativelanguage.googleapis.com/v1beta/models/"+model+":generateContent", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", key)
	var res struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text       string `json:"text"`
					InlineData *struct {
						Data string `json:"data"`
					} `json:"inlineData"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
		PromptFeedback struct {
			BlockReason string `json:"blockReason"`
		} `json:"promptFeedback"`
	}
	if err := postJSON(req, &res); err != nil {
		return nil, err
	}
	var notes []string
	for _, c := range res.Candidates {
		for _, p := range c.Content.Parts {
			if p.InlineData != nil {
				return base64.StdEncoding.DecodeString(p.InlineData.Data)
			}
			if p.Text != "" {
				notes = append(notes, p.Text)
			}
		}
	}
	if res.PromptFeedback.BlockReason != "" {
		return nil, errors.New("blocked: " + res.PromptFeedback.BlockReason)
	}
	if len(notes) > 0 {
		return nil, errors.New("no image returned: " + strings.Join(notes, " "))
	}
	return nil, errors.New("no image returned")
}

func generateOpenAI(ctx context.Context, prompt string, dir string, images []string) ([]byte, error) {
	key := imageKey("openai.key", "OPENAI_API_KEY")
	if key == "" {
		return nil, errors.New("no OpenAI key: set OPENAI_API_KEY or put it in ~/.config/stanza/openai.key")
	}
	model := envOr("STANZA_OPENAI_IMAGE_MODEL", "gpt-image-2")
	var req *http.Request
	if len(images) == 0 {
		body, _ := json.Marshal(map[string]any{"model": model, "prompt": prompt, "n": 1})
		req, _ = http.NewRequestWithContext(ctx, "POST", "https://api.openai.com/v1/images/generations", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	} else {
		// the edits endpoint takes the references as image[] parts
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		w.WriteField("model", model)
		w.WriteField("prompt", prompt)
		w.WriteField("n", "1")
		for _, n := range images {
			b, err := os.ReadFile(filepath.Join(dir, n))
			if err != nil {
				return nil, err
			}
			h := textproto.MIMEHeader{}
			h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="image[]"; filename=%q`, n))
			h.Set("Content-Type", imageMime(n))
			pw, _ := w.CreatePart(h)
			pw.Write(b)
		}
		w.Close()
		req, _ = http.NewRequestWithContext(ctx, "POST", "https://api.openai.com/v1/images/edits", &buf)
		req.Header.Set("Content-Type", w.FormDataContentType())
	}
	req.Header.Set("Authorization", "Bearer "+key)
	var res struct {
		Data []struct {
			B64 string `json:"b64_json"`
		} `json:"data"`
	}
	if err := postJSON(req, &res); err != nil {
		return nil, err
	}
	for _, d := range res.Data {
		if d.B64 != "" {
			return base64.StdEncoding.DecodeString(d.B64)
		}
	}
	return nil, errors.New("no image returned")
}

// generateImage runs one request and saves the picture under outDir.
func generateImage(ctx context.Context, skillID, provider, prompt, outDir string, status func(string)) (string, error) {
	if strings.ContainsAny(skillID, `/\`) || skillID == "" || skillID == "." || skillID == ".." {
		return "", errors.New("no such skill")
	}
	dir := filepath.Join(imageSkillsDir(), skillID)
	s, err := parseImageSkill(dir)
	if err != nil {
		return "", fmt.Errorf("skill %q not found in %s", skillID, imageSkillsDir())
	}
	full := imagePrompt(s, prompt)
	var data []byte
	switch provider {
	case "google":
		data, err = generateGoogle(ctx, full, dir, s.Images)
	case "openai":
		data, err = generateOpenAI(ctx, full, dir, s.Images)
	case "codex":
		data, err = generateCodex(ctx, full, dir, s.Images, status)
	case "antigravity":
		data, err = generateAntigravity(ctx, full, dir, s.Images, status)
	default:
		err = errors.New("unknown provider " + provider)
	}
	if err != nil {
		return "", err
	}
	ext := ".png"
	if bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}) {
		ext = ".jpg"
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", err
	}
	p := filepath.Join(outDir, fmt.Sprintf("%s-%s-%s%s", skillID, provider, time.Now().Format("20060102-150405"), ext))
	return p, os.WriteFile(p, data, 0o644)
}

// ---- subscriptions: the Codex and Antigravity CLIs generate with the
// user's ChatGPT or Google plan, no API key needed.

type imageProvider struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// findTool looks in PATH and in ~/.local/bin, which a desktop launch often
// doesn't have in its PATH.
func findTool(name string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	home, _ := os.UserHomeDir()
	p := filepath.Join(home, ".local", "bin", name)
	if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
		return p
	}
	return ""
}

func imageProviders() []imageProvider {
	var out []imageProvider
	if findTool("codex") != "" {
		out = append(out, imageProvider{"codex", "ChatGPT (Codex)"})
	}
	if findTool("agy") != "" {
		out = append(out, imageProvider{"antigravity", "Gemini (Antigravity)"})
	}
	if imageKey("openai.key", "OPENAI_API_KEY") != "" {
		out = append(out, imageProvider{"openai", "OpenAI API"})
	}
	if imageKey("gemini.key", "GEMINI_API_KEY", "GOOGLE_API_KEY") != "" {
		out = append(out, imageProvider{"google", "Gemini API"})
	}
	return out
}

func agentPrompt(prompt string, refs string) string {
	return "Create exactly one image with your image generation tool, following the instructions below. " + refs +
		"Do nothing else: don't write other files, run commands or ask questions.\n\n" + prompt
}

// newestImage returns the newest picture in dir modified after since.
func newestImage(dir string, since time.Time) ([]byte, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var best string
	var bestT time.Time
	for _, e := range entries {
		if e.IsDir() || !imageExts[strings.ToLower(filepath.Ext(e.Name()))] {
			continue
		}
		if info, err := e.Info(); err == nil && info.ModTime().After(since) && info.ModTime().After(bestT) {
			best, bestT = filepath.Join(dir, e.Name()), info.ModTime()
		}
	}
	if best == "" {
		return nil, errors.New("no image found")
	}
	return os.ReadFile(best)
}

// watchFirstImage hands the first picture that shows up in dir to take,
// once its size has stopped changing (so it is completely written).
func watchFirstImage(ctx context.Context, dir string, since time.Time, take func([]byte)) {
	t := time.NewTicker(300 * time.Millisecond)
	defer t.Stop()
	sizes := map[string]int64{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if e.IsDir() || !imageExts[strings.ToLower(filepath.Ext(e.Name()))] {
				continue
			}
			info, err := e.Info()
			if err != nil || !info.ModTime().After(since) || info.Size() == 0 {
				continue
			}
			p := filepath.Join(dir, e.Name())
			if sizes[p] == info.Size() {
				if b, err := os.ReadFile(p); err == nil {
					take(b)
					return
				}
			}
			sizes[p] = info.Size()
		}
	}
}

// runLines runs cmd and hands each stdout line to f; the error includes the
// end of stderr.
func runLines(cmd *exec.Cmd, f func(line []byte)) error {
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for sc.Scan() {
		f(sc.Bytes())
	}
	if err := cmd.Wait(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if i := strings.LastIndex(msg, "\n"); i >= 0 && len(msg) > 400 {
			msg = msg[i+1:]
		}
		if msg != "" {
			return fmt.Errorf("%v: %s", err, msg)
		}
		return err
	}
	return nil
}

func generateCodex(ctx context.Context, prompt, dir string, images []string, status func(string)) ([]byte, error) {
	bin := findTool("codex")
	if bin == "" {
		return nil, errors.New("codex is not installed")
	}
	args := []string{"exec", "--json", "--skip-git-repo-check", "--ephemeral", "-s", "read-only", "-C", dir}
	for _, n := range images {
		args = append(args, "-i", filepath.Join(dir, n))
	}
	args = append(args, "-") // prompt from stdin, so -i can't swallow it
	cmd := exec.CommandContext(ctx, bin, args...)
	refs := ""
	if len(images) > 0 {
		refs = "The attached images are the reference images. "
	}
	cmd.Stdin = strings.NewReader(agentPrompt(prompt, refs))
	start := time.Now()
	var thread, said, failed string
	status("Starting Codex…")
	err := runLines(cmd, func(line []byte) {
		var ev struct {
			Type     string `json:"type"`
			ThreadID string `json:"thread_id"`
			Message  string `json:"message"`
			Error    struct {
				Message string `json:"message"`
			} `json:"error"`
			Item struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"item"`
		}
		if json.Unmarshal(line, &ev) != nil {
			return
		}
		switch ev.Type {
		case "thread.started":
			thread = ev.ThreadID
		case "turn.started":
			status("Generating…")
		case "item.completed":
			if ev.Item.Type == "agent_message" && strings.TrimSpace(ev.Item.Text) != "" {
				said = ev.Item.Text
			}
		case "error", "turn.failed":
			if failed = ev.Message; failed == "" {
				failed = ev.Error.Message
			}
		}
	})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if failed != "" {
		return nil, errors.New(failed)
	}
	if err != nil {
		return nil, err
	}
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		h, _ := os.UserHomeDir()
		home = filepath.Join(h, ".codex")
	}
	if thread != "" {
		if b, err := newestImage(filepath.Join(home, "generated_images", thread), start); err == nil {
			return b, nil
		}
	}
	if said != "" {
		return nil, errors.New("Codex made no image: " + said)
	}
	return nil, errors.New("Codex made no image")
}

func generateAntigravity(ctx context.Context, prompt, dir string, images []string, status func(string)) ([]byte, error) {
	bin := findTool("agy")
	if bin == "" {
		return nil, errors.New("agy is not installed")
	}
	refs := ""
	if len(images) > 0 {
		var paths []string
		for _, n := range images {
			paths = append(paths, filepath.Join(dir, n))
		}
		refs = "Use these files as the reference images: " + strings.Join(paths, ", ") + ". "
	}
	// The agent's image helper likes to review and redo its picture, which
	// doubles the time. The first finished picture is the answer: as soon
	// as one is completely written, take it and stop agy.
	run, stop := context.WithCancel(ctx)
	defer stop()
	refs += "Call the image tool once; don't review, revise or regenerate the result. "
	// a light model is plenty for calling the image tool, and much faster
	model := envOr("STANZA_AGY_MODEL", "gemini-4-hydrogen-low")
	cmd := exec.CommandContext(run, bin, "-p", agentPrompt(prompt, refs), "--output-format", "stream-json", "--model", model)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader("")
	start := time.Now()
	var conv, response, result string
	var mu sync.Mutex
	var got []byte
	take := func(b []byte) {
		mu.Lock()
		if got == nil {
			got = b
		}
		mu.Unlock()
		stop()
	}
	home, _ := os.UserHomeDir()
	brain := filepath.Join(home, ".gemini", "antigravity-cli", "brain")
	status("Starting Antigravity…")
	err := runLines(cmd, func(line []byte) {
		var ev struct {
			Event          string `json:"event"`
			ConversationID string `json:"conversation_id"`
			Step           struct {
				State    string `json:"state"`
				StepType string `json:"step_type"`
				Subagent struct {
					Subagents []struct {
						TypeName string `json:"type_name"`
					} `json:"subagents"`
				} `json:"subagent_info"`
			} `json:"step_update"`
			Result struct {
				ConversationID string `json:"conversation_id"`
				Status         string `json:"status"`
				Response       string `json:"response"`
			} `json:"result"`
		}
		if json.Unmarshal(line, &ev) != nil {
			return
		}
		switch ev.Event {
		case "init":
			conv = ev.ConversationID
			status("Thinking…")
			if conv != "" {
				go watchFirstImage(run, filepath.Join(brain, conv), start, take)
			}
		case "step_update":
			if ev.Step.StepType != "subagent" {
				break
			}
			for _, s := range ev.Step.Subagent.Subagents {
				if !strings.Contains(s.TypeName, "image") {
					continue
				}
				if ev.Step.State == "ACTIVE" {
					status("Drawing…")
				} else if ev.Step.State == "DONE" && conv != "" {
					if b, err := newestImage(filepath.Join(brain, conv), start); err == nil {
						take(b)
					}
				}
			}
		case "result":
			if ev.Result.ConversationID != "" {
				conv = ev.Result.ConversationID
			}
			result, response = ev.Result.Status, ev.Result.Response
		}
	})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	mu.Lock()
	b := got
	mu.Unlock()
	if b != nil {
		return b, nil
	}
	if err != nil {
		return nil, err
	}
	if conv != "" {
		if b, err := newestImage(filepath.Join(brain, conv), start); err == nil {
			return b, nil
		}
	}
	if response != "" {
		return nil, errors.New("Antigravity made no image: " + strings.TrimSpace(response))
	}
	return nil, errors.New("Antigravity made no image (" + strings.ToLower(result) + ")")
}
