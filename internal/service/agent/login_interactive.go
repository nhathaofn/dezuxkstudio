package agent

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"

	"app/internal/apperr"
	domainagent "app/internal/domain/agent"
	"app/internal/proc"
	"app/internal/safego"
)

// Interactive sign-in. The CLI is run using its official vendor sign-in command; what it prints (the
// page to open, a one-time device code, or a paste-code prompt) is passed to the UI as a LoginPrompt,
// and a code the user pastes back is written to the CLI's stdin. Nothing here knows a CLI by name:
// the primary and fallback commands come from the registry (ProviderSpec.Login).

var (
	// ANSI colour/cursor sequences and OSC-8 hyperlinks that terminals render but a UI must not show.
	reANSI = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)
	reURL  = regexp.MustCompile(`https?://[^\s<>"']+`)
	// A one-time device code such as EB40-Z9TLH: groups of letters/digits joined by a dash.
	reCode = regexp.MustCompile(`\b[A-Z0-9]{4,}-[A-Z0-9]{4,}\b`)
)

// maxLoginOutput bounds how much of a CLI's sign-in output is kept for parsing.
const maxLoginOutput = 64 << 10

// maxPastedCode bounds a pasted authorization code.
const maxPastedCode = 2048

// loginSession is one running sign-in.
type loginSession struct {
	cancel context.CancelFunc
	mu     sync.Mutex
	stdin  io.WriteCloser
}

type resolvedLoginCmd struct {
	args         []string
	pasteCode    bool
	opensBrowser bool
	hasAlternate bool
	method       string
}

func resolveLoginCmd(spec domainagent.LoginSpec, method string) (resolvedLoginCmd, error) {
	m := strings.ToLower(strings.TrimSpace(method))
	useAlt := (m == "device" || m == "manual") && len(spec.AltArgs) > 0
	if useAlt {
		return resolvedLoginCmd{
			args:         spec.AltArgs,
			pasteCode:    spec.AltPasteCode,
			opensBrowser: false,
			hasAlternate: false,
			method:       m,
		}, nil
	}
	if len(spec.Args) == 0 {
		return resolvedLoginCmd{}, apperr.Validation("this provider has no interactive sign-in command")
	}
	activeMethod := "browser"
	if !spec.OpensBrowser {
		activeMethod = "device"
	}
	return resolvedLoginCmd{
		args:         spec.Args,
		pasteCode:    spec.PasteCode,
		opensBrowser: spec.OpensBrowser,
		hasAlternate: len(spec.AltArgs) > 0,
		method:       activeMethod,
	}, nil
}

// parseLoginPrompt extracts the page and one-time code from a CLI's sign-in output.
func parseLoginPrompt(output string) (url, code string) {
	clean := reANSI.ReplaceAllString(output, "")
	for _, m := range reURL.FindAllString(clean, -1) {
		trimmed := strings.TrimRight(m, ".,;)")
		// Prefer external https sign-in URLs over local callback notices like http://localhost:1455.
		if strings.HasPrefix(trimmed, "https://") {
			url = trimmed
			break
		}
		if url == "" {
			url = trimmed
		}
	}
	code = reCode.FindString(clean)
	return url, code
}

func outputAsksForPastedCode(output string) bool {
	lower := strings.ToLower(reANSI.ReplaceAllString(output, ""))
	return strings.Contains(lower, "paste code") ||
		strings.Contains(lower, "authorization code") ||
		strings.Contains(lower, "enter the code") ||
		strings.Contains(lower, "paste the code")
}

// interactiveLogin runs the provider's primary sign-in command and returns when the CLI exits.
func (s *Service) interactiveLogin(ctx context.Context, id domainagent.ProviderID, executable string, env []string) error {
	return s.interactiveLoginWithMethod(ctx, id, executable, env, "")
}

// interactiveLoginWithMethod runs the provider's official sign-in command (primary browser OAuth or
// optional fallback device/manual method) and streams prompts to the UI via onLoginPrompt.
func (s *Service) interactiveLoginWithMethod(ctx context.Context, id domainagent.ProviderID, executable string, env []string, method string) error {
	spec := domainagent.Registry[id].Login
	resolved, err := resolveLoginCmd(spec, method)
	if err != nil {
		return err
	}
	runCtx, cancel := context.WithCancel(ctx) // the caller bounds ctx (Limits.LoginTimeout)
	defer cancel()
	sess := &loginSession{cancel: cancel}

	s.loginMu.Lock()
	if prev := s.logins[id]; prev != nil {
		prev.cancel() // a second attempt replaces a forgotten first one
	}
	s.logins[id] = sess
	s.loginMu.Unlock()
	defer func() {
		s.loginMu.Lock()
		if s.logins[id] == sess {
			delete(s.logins, id)
		}
		s.loginMu.Unlock()
	}()

	cmd := proc.Command(runCtx, executable, resolved.args...)
	cmd.Env = env
	out, w := io.Pipe()
	defer out.Close()
	defer w.Close()
	cmd.Stdout, cmd.Stderr = w, w
	if resolved.pasteCode {
		stdin, err := cmd.StdinPipe()
		if err != nil {
			return fmt.Errorf("%s sign-in: %w", id, err)
		}
		sess.mu.Lock()
		sess.stdin = stdin
		sess.mu.Unlock()
		defer stdin.Close()
	}
	if err := proc.Start(cmd); err != nil {
		return fmt.Errorf("%s sign-in could not start: %w", id, err)
	}
	defer proc.Release(cmd)

	// Emit an initial prompt right away for browser-callback flows (like `agy login` or `codex login`)
	// so the UI immediately shows waiting status and a cancel/fallback button even if the CLI stays quiet.
	initial := domainagent.LoginPrompt{
		ProviderID:     id,
		PasteCode:      resolved.pasteCode,
		OpenURL:        !resolved.opensBrowser,
		WaitingBrowser: resolved.opensBrowser,
		HasAlternate:   resolved.hasAlternate,
		Method:         resolved.method,
	}
	if resolved.opensBrowser {
		s.emitLoginPrompt(initial)
	}

	var tail strings.Builder
	read := make(chan struct{})
	safego.Go("agent-login-output", func() {
		defer close(read)
		defer out.Close()
		s.watchLoginOutput(id, resolved, initial, out, &tail)
	})
	waitErr := cmd.Wait()
	_ = w.Close()
	<-read
	if waitErr != nil {
		if runCtx.Err() != nil && ctx.Err() == nil {
			return fmt.Errorf("%s sign-in was cancelled", id)
		}
		return fmt.Errorf("%s sign-in failed: %s", id, loginFailureDetail(tail.String(), waitErr))
	}
	return nil
}

// watchLoginOutput reads the CLI's output, tells the UI whenever the page or code it shows changes, and
// keeps the last part for an error message.
func (s *Service) watchLoginOutput(id domainagent.ProviderID, resolved resolvedLoginCmd, initial domainagent.LoginPrompt, r io.Reader, tail *strings.Builder) {
	var seen strings.Builder
	last := domainagent.LoginPrompt{}
	if resolved.opensBrowser {
		last = initial
	}
	buf := make([]byte, 4096)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			seen.Write(buf[:n])
			if seen.Len() > maxLoginOutput {
				keep := seen.String()[seen.Len()-maxLoginOutput/2:]
				seen.Reset()
				seen.WriteString(keep)
			}
			raw := seen.String()
			url, code := parseLoginPrompt(raw)
			paste := resolved.pasteCode && (outputAsksForPastedCode(raw) || url != "")
			if url != "" || code != "" {
				p := domainagent.LoginPrompt{
					ProviderID:     id,
					URL:            url,
					Code:           code,
					PasteCode:      paste,
					OpenURL:        !resolved.opensBrowser,
					WaitingBrowser: resolved.opensBrowser && code == "",
					HasAlternate:   resolved.hasAlternate,
					Method:         resolved.method,
				}
				if p != last {
					last = p
					s.emitLoginPrompt(p)
				}
			}
		}
		if err != nil {
			break
		}
	}
	tail.WriteString(reANSI.ReplaceAllString(seen.String(), ""))
}

// loginFailureDetail is the last meaningful line the CLI printed, with anything key-like removed.
func loginFailureDetail(output string, err error) string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			return redactSecrets(firstLineTrimmedMax(line, 300))
		}
	}
	return err.Error()
}

func (s *Service) emitLoginPrompt(p domainagent.LoginPrompt) {
	if s.onLoginPrompt != nil {
		s.onLoginPrompt(p)
	}
}

func (s *Service) loginSessionFor(id domainagent.ProviderID) *loginSession {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	return s.logins[id]
}

// SubmitLoginCode hands the code the user copied from the sign-in page to the running sign-in.
func (s *Service) SubmitLoginCode(_ context.Context, id domainagent.ProviderID, code string) error {
	if err := domainagent.ValidateProviderID(id); err != nil {
		return err
	}
	code = strings.TrimSpace(strings.NewReplacer("\r", "", "\n", "").Replace(code))
	if code == "" || len(code) > maxPastedCode {
		return apperr.Validation("the sign-in code is empty or too long")
	}
	sess := s.loginSessionFor(id)
	if sess == nil {
		return apperr.NotFound("no sign-in is waiting for a code")
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if sess.stdin == nil {
		return apperr.NotFound("no sign-in is waiting for a code")
	}
	if _, err := io.WriteString(sess.stdin, code+"\n"); err != nil {
		return apperr.Unavailable("the sign-in is no longer running")
	}
	return nil
}

// CancelLogin stops a running sign-in (the user closed the dialog).
func (s *Service) CancelLogin(_ context.Context, id domainagent.ProviderID) {
	if sess := s.loginSessionFor(id); sess != nil {
		sess.cancel()
	}
}
