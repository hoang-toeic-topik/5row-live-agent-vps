package audio

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// TTS turns a sentence into an audio file on disk (served to the overlay).
type TTS interface {
	Name() string
	Available() bool
	// Synth writes the audio into dir and returns the file name.
	Synth(ctx context.Context, text string, opt Options, dir string) (string, error)
}

type Options struct {
	Voice string
	Rate  float64
}

func cacheName(provider, text string, opt Options, ext string) string {
	h := sha256.Sum256([]byte(provider + "|" + opt.Voice + "|" + strconv.FormatFloat(opt.Rate, 'f', 2, 64) + "|" + text))
	return provider + "-" + hex.EncodeToString(h[:12]) + ext
}

func cached(dir, name string) bool {
	st, err := os.Stat(filepath.Join(dir, name))
	return err == nil && st.Size() > 0
}

func writeAtomic(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// --- ElevenLabs ---

type ElevenLabs struct {
	Key      func() string // read on demand from env / secret store
	VoiceID  string        // default voice when Options.Voice is empty
	Model    string
	Language string
	HTTP     *http.Client
	BaseURL  string
}

func (e *ElevenLabs) Name() string { return "elevenlabs" }
func (e *ElevenLabs) Available() bool {
	return e.Key != nil && e.Key() != "" && e.voice(Options{}) != ""
}

func (e *ElevenLabs) voice(o Options) string {
	if o.Voice != "" && len(o.Voice) >= 16 && !strings.ContainsAny(o.Voice, " /") {
		return o.Voice
	}
	return e.VoiceID
}

func (e *ElevenLabs) Synth(ctx context.Context, text string, opt Options, dir string) (string, error) {
	voice := e.voice(opt)
	name := cacheName("el", text, Options{Voice: voice + "|" + e.Model, Rate: opt.Rate}, ".mp3")
	if cached(dir, name) {
		return name, nil
	}
	key := ""
	if e.Key != nil {
		key = e.Key()
	}
	if key == "" || voice == "" {
		return "", errors.New("elevenlabs: no key or voice")
	}
	body := map[string]any{"text": text}
	if e.Model != "" {
		body["model_id"] = e.Model
	}
	if e.Language != "" && (strings.Contains(e.Model, "turbo") || strings.Contains(e.Model, "flash")) {
		body["language_code"] = e.Language
	}
	if opt.Rate > 0 && opt.Rate != 1 {
		r := opt.Rate
		if r < 0.7 {
			r = 0.7
		}
		if r > 1.2 {
			r = 1.2
		}
		body["voice_settings"] = map[string]any{"speed": r}
	}
	b, _ := json.Marshal(body)
	base := e.BaseURL
	if base == "" {
		base = "https://api.elevenlabs.io"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/text-to-speech/"+voice+"?output_format=mp3_44100_128", bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	req.Header.Set("xi-api-key", key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "audio/mpeg")
	hc := e.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode != 200 {
		msg := string(data)
		if len(msg) > 160 {
			msg = msg[:160]
		}
		return "", fmt.Errorf("elevenlabs: http %d: %s", resp.StatusCode, msg)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return name, writeAtomic(filepath.Join(dir, name), data)
}

// --- System TTS: Windows SAPI (PowerShell System.Speech) or espeak(-ng) ---

type System struct{}

func (System) Name() string {
	if runtime.GOOS == "windows" {
		return "sapi"
	}
	return "espeak"
}

func espeakBin() string {
	for _, b := range []string{"espeak-ng", "espeak"} {
		if p, err := exec.LookPath(b); err == nil {
			return p
		}
	}
	return ""
}

func (System) Available() bool {
	if runtime.GOOS == "windows" {
		_, err := exec.LookPath("powershell")
		return err == nil
	}
	return espeakBin() != ""
}

// sapiScript prefers a Vietnamese OneCore voice (e.g. "Microsoft An", installed via
// Settings > Time & language > Speech > Add voices) through WinRT, and falls back to
// classic System.Speech when no vi-VN voice exists.
const sapiScript = `$ErrorActionPreference='Stop';[Console]::InputEncoding=[Text.Encoding]::UTF8;$t=[Console]::In.ReadToEnd()
try{Add-Type -AssemblyName System.Runtime.WindowsRuntime
$null=[Windows.Media.SpeechSynthesis.SpeechSynthesizer,Windows.Media.SpeechSynthesis,ContentType=WindowsRuntime]
$v=[Windows.Media.SpeechSynthesis.SpeechSynthesizer]::AllVoices|?{$_.Language -like 'vi*'}|select -First 1
if(-not $v){throw 'novi'}
$s=New-Object Windows.Media.SpeechSynthesis.SpeechSynthesizer;$s.Voice=$v
try{$s.Options.SpeakingRate=[double]$env:TT_SPEED}catch{}
$m=([System.WindowsRuntimeSystemExtensions].GetMethods()|?{$_.Name -eq 'AsTask' -and $_.GetParameters().Count -eq 1 -and $_.GetParameters()[0].ParameterType.Name -eq 'IAsyncOperation` + "`" + `1'})[0]
$k=$m.MakeGenericMethod([Windows.Media.SpeechSynthesis.SpeechSynthesisStream]).Invoke($null,@($s.SynthesizeTextToStreamAsync($t)));$k.Wait()
$r=[System.IO.WindowsRuntimeStreamExtensions]::AsStreamForRead($k.Result);$f=[IO.File]::Create($env:TT_OUT);$r.CopyTo($f);$f.Close();exit 0}catch{}
Add-Type -AssemblyName System.Speech;$s=New-Object System.Speech.Synthesis.SpeechSynthesizer
$vi=$s.GetInstalledVoices()|?{$_.VoiceInfo.Culture.Name -like 'vi*'}|select -First 1
if($vi){$s.SelectVoice($vi.VoiceInfo.Name)}elseif($env:TT_VOICE){try{$s.SelectVoice($env:TT_VOICE)}catch{}}
$s.Rate=[int]$env:TT_RATE;$s.SetOutputToWaveFile($env:TT_OUT);$s.Speak($t);$s.Dispose()`

func (s System) Synth(ctx context.Context, text string, opt Options, dir string) (string, error) {
	name := cacheName(s.Name(), text, opt, ".wav")
	if cached(dir, name) {
		return name, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	out := filepath.Join(dir, name)
	tmp := out + ".tmp.wav"
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		// SAPI rate is -10…10; map 0.5–2.0 around 0.
		rate := int((opt.Rate - 1) * 10)
		cmd = exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", sapiScript)
		cmd.Env = append(os.Environ(), "TT_OUT="+tmp, "TT_RATE="+strconv.Itoa(rate), "TT_SPEED="+strconv.FormatFloat(opt.Rate, 'f', 2, 64), "TT_VOICE="+opt.Voice)
		hideWindow(cmd)
	} else {
		bin := espeakBin()
		if bin == "" {
			return "", errors.New("espeak not installed")
		}
		voice := opt.Voice
		if voice == "" || len(voice) > 12 {
			voice = "vi"
		}
		wpm := int(170 * opt.Rate)
		cmd = exec.CommandContext(ctx, bin, "-v", voice, "-s", strconv.Itoa(wpm), "-w", tmp, "--stdin")
	}
	cmd.Stdin = strings.NewReader(text) // text via stdin: no shell/argument injection
	if b, err := cmd.CombinedOutput(); err != nil {
		os.Remove(tmp)
		return "", fmt.Errorf("%s: %v %s", s.Name(), err, strings.TrimSpace(string(b)))
	}
	return name, os.Rename(tmp, out)
}

// --- Log only ---

type LogOnly struct{}

func (LogOnly) Name() string    { return "log-only" }
func (LogOnly) Available() bool { return true }
func (LogOnly) Synth(context.Context, string, Options, string) (string, error) {
	return "", errors.New("no TTS available (log only)")
}
