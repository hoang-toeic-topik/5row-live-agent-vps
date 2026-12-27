package audio

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Piper is the small offline TTS used only for viewer names in voice-pack
// lines (https://github.com/rhasspy/piper). It runs the piper executable once
// per new name, text on stdin, and caches the WAV by text in the cache dir.
//
// Bin is piper.exe (rhasspy/piper Windows release) or a Python launcher with
// Args {"-m", "piper"} (OHF-Voice/piper1-gpl); both take -m/-f/-s.
type Piper struct {
	Bin     string
	Args    []string
	Model   string // vi_VN-*.onnx (its .onnx.json next to it)
	Speaker string // speaker id for multi-speaker models; "" = default
}

func (p *Piper) Name() string { return "piper" }

func (p *Piper) Available() bool {
	if p == nil || p.Bin == "" || p.Model == "" {
		return false
	}
	if _, err := os.Stat(p.Model); err != nil {
		return false
	}
	if _, err := os.Stat(p.Model + ".json"); err != nil {
		return false
	}
	if filepath.IsAbs(p.Bin) || strings.ContainsAny(p.Bin, `/\`) {
		st, err := os.Stat(p.Bin)
		return err == nil && !st.IsDir()
	}
	_, err := exec.LookPath(p.Bin)
	return err == nil
}

// Synth: opt.Voice, when set, is the speaker id (per pack voice).
func (p *Piper) Synth(ctx context.Context, text string, opt Options, dir string) (string, error) {
	text = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(text, "\n", " "), "\r", " "))
	if text == "" {
		return "", errors.New("piper: empty text")
	}
	speaker := p.Speaker
	if opt.Voice != "" {
		speaker = opt.Voice
	}
	for _, r := range speaker {
		if r < '0' || r > '9' {
			return "", fmt.Errorf("piper: speaker must be a number")
		}
	}
	name := cacheName("piper", text, Options{Voice: filepath.Base(p.Model) + "|" + speaker, Rate: opt.Rate}, ".wav")
	if cached(dir, name) {
		return name, nil
	}
	if !p.Available() {
		return "", errors.New("piper: not installed (bin/model missing)")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	out := filepath.Join(dir, name)
	tmp := out + ".tmp.wav"
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	args := append(append([]string{}, p.Args...), "-m", p.Model, "-f", tmp)
	if speaker != "" {
		args = append(args, "-s", speaker)
	}
	if opt.Rate > 0 && opt.Rate != 1 {
		args = append(args, "--length_scale", fmt.Sprintf("%.2f", 1/opt.Rate))
	}
	cmd := exec.CommandContext(ctx, p.Bin, args...)
	cmd.Stdin = strings.NewReader(text + "\n") // stdin: no argument injection
	if runtime.GOOS == "windows" {
		hideWindow(cmd)
	}
	if b, err := cmd.CombinedOutput(); err != nil {
		os.Remove(tmp)
		msg := strings.TrimSpace(string(b))
		if len(msg) > 200 {
			msg = msg[len(msg)-200:]
		}
		return "", fmt.Errorf("piper: %v %s", err, msg)
	}
	if st, err := os.Stat(tmp); err != nil || st.Size() < 100 {
		os.Remove(tmp)
		return "", errors.New("piper: no audio written")
	}
	return name, os.Rename(tmp, out)
}

// FindPiper looks for piper(.exe) and a vi_VN-*.onnx voice in dir (the
// release puts them in <AudioDir>/piper). Empty strings when not found.
func FindPiper(dir string) (bin string, args []string, model string) {
	for _, n := range []string{"piper.exe", "piper"} {
		p := filepath.Join(dir, n)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			bin = p
			break
		}
	}
	if bin == "" {
		// The release bundle: an embeddable Python with piper-tts in dir/python.
		// -X utf8 makes stdin UTF-8 on Windows (else names arrive in the ANSI code
		// page), -I keeps the working dir and PYTHONPATH out of the import path.
		for _, n := range []string{filepath.Join("python", "python.exe"), filepath.Join("python", "bin", "python3")} {
			p := filepath.Join(dir, n)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				bin, args = p, []string{"-I", "-X", "utf8", "-m", "piper_tts"}
				break
			}
		}
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "vi_VN-*.onnx")); len(m) > 0 {
		model = m[0]
	}
	return bin, args, model
}
