//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/chromedp/chromedp"
)

// browserProxy, if set, is the proxy Chrome reaches the sign-in pages
// through: the CLI's SOCKS5 proxy onto the mesh.
var browserProxy string

func browserOptions(spkiPin string) []chromedp.ExecAllocatorOption {
	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(chromePath()),
		chromedp.Flag("ignore-certificate-errors-spki-list", spkiPin),
		// The edge's names, whatever this machine's DNS does.
		chromedp.Flag("host-resolver-rules", "MAP *."+sslip+" "+address),
	)
	if browserProxy != "" {
		opts = append(opts, chromedp.ProxyServer(browserProxy))
	}
	return opts
}

func chromePath() string {
	if p := os.Getenv("CHROME"); p != "" {
		return p
	}
	return "google-chrome"
}

// signIn opens the sign-in URL in headless Chrome and goes through
// Zitadel's login pages as a person would, until the provider redirects to
// the CLI's loopback listener (done reports that). Chrome trusts the
// identity provider's certificate by its SPKI pin (base64).
func signIn(ctx context.Context, url, spkiPin, login, password string, done <-chan struct{}) error {
	actx, cancelA := chromedp.NewExecAllocator(ctx, browserOptions(spkiPin)...)
	defer cancelA()
	bctx, cancel := chromedp.NewContext(actx)
	defer cancel()
	bctx, cancelT := context.WithTimeout(bctx, 90*time.Second)
	defer cancelT()

	submit := chromedp.CSS(`button[data-testid="submit-button"]`)
	isEnabled := chromedp.Evaluate[bool](`(function(){var b=document.querySelector('button[data-testid="submit-button"]');return !!b && !b.disabled})()`)
	waitEnabled := chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
		for {
			ok, err := isEnabled(ctx, t)
			if err != nil {
				return err
			}
			if ok {
				return nil
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(100 * time.Millisecond):
			}
		}
	})
	step := func(field chromedp.CSS, value string, then chromedp.CSS) error {
		var last error
		for attempt := 0; attempt < 3; attempt++ {
			fctx, fc := context.WithTimeout(bctx, 20*time.Second)
			err := chromedp.Do(fctx, chromedp.WaitVisible(field))
			fc()
			if err != nil {
				last = err
				continue
			}
			acts := []chromedp.Action[chromedp.Void]{chromedp.Sleep(300 * time.Millisecond)} // the Next.js page hydrates
			if value != "" {
				acts = append(acts, chromedp.SendKeys(field, value))
			}
			if err := chromedp.Do(bctx, append(acts, waitEnabled, chromedp.Click(submit))...); err != nil {
				return err
			}
			if then == "" {
				return nil
			}
			wctx, c := context.WithTimeout(bctx, 15*time.Second)
			last = chromedp.Do(wctx, chromedp.WaitVisible(then))
			c()
			if last == nil {
				return nil
			}
		}
		return last
	}
	// A fresh Chrome sometimes fails its first load with
	// ERR_CERT_VERIFIER_CHANGED while its verifier starts: load again.
	for attempt := 0; ; attempt++ {
		err := chromedp.Do(bctx, chromedp.Navigate(url))
		if err == nil {
			break
		}
		if attempt == 2 || !strings.Contains(err.Error(), "ERR_CERT_VERIFIER_CHANGED") {
			return fmt.Errorf("open %s: %w", url, err)
		}
		time.Sleep(500 * time.Millisecond)
	}
	if err := step(`input[name="loginName"]`, login, `input[type="password"]`); err != nil {
		loc, _ := chromedp.Run(bctx, chromedp.Location())
		text, _ := chromedp.Run(bctx, chromedp.Evaluate[string](`document.body ? document.body.innerText.slice(0, 400) : ""`))
		return fmt.Errorf("login name page (at %s, showing %q): %w", loc, text, err)
	}
	if err := step(`input[type="password"]`, password, ""); err != nil {
		return fmt.Errorf("password page: %w", err)
	}
	pwAt := time.Now()
	deadline := time.After(45 * time.Second)
	for {
		select {
		case <-done:
			return nil
		case <-deadline:
			loc, _ := chromedp.Run(bctx, chromedp.Location())
			text, _ := chromedp.Run(bctx, chromedp.Evaluate[string](`document.body ? document.body.innerText.slice(0, 400) : ""`))
			return fmt.Errorf("no redirect to the CLI; the browser stopped at %s, showing %q", loc, text)
		case <-time.After(300 * time.Millisecond):
			// A click the page lost before it hydrated: submit again.
			if loc, _ := chromedp.Run(bctx, chromedp.Location()); strings.Contains(loc, "/login/password") && time.Since(pwAt) > 5*time.Second {
				pwAt = time.Now()
				_ = step(`input[type="password"]`, "", "")
				continue
			}
			// An optional step such as setting up a second factor.
			_, _ = chromedp.Run(bctx, chromedp.Evaluate[bool](`(function(){var b=[...document.querySelectorAll('button')].find(b=>b.textContent.trim()==='Skip');if(b){b.click();return true}return false})()`))
		}
	}
}

// deviceSignIn goes through Zitadel's device pages (the v1 login, which
// /device leads to): the user code, the login name, the password, then the
// consent, until done.
func deviceSignIn(ctx context.Context, url, userCode, spkiPin, login, password string, done <-chan struct{}) error {
	actx, cancelA := chromedp.NewExecAllocator(ctx, browserOptions(spkiPin)...)
	defer cancelA()
	bctx, cancel := chromedp.NewContext(actx)
	defer cancel()
	bctx, cancelT := context.WithTimeout(bctx, 60*time.Second)
	defer cancelT()
	page := func() string {
		loc, _ := chromedp.Run(bctx, chromedp.Location())
		text, _ := chromedp.Run(bctx, chromedp.Evaluate[string](`document.body ? document.body.innerText.slice(0, 300) : ""`))
		return fmt.Sprintf("at %s, showing %q", loc, text)
	}
	fill := func(field, value string) error {
		fctx, c := context.WithTimeout(bctx, 20*time.Second)
		defer c()
		if err := chromedp.Do(fctx, chromedp.WaitVisible(chromedp.CSS(field)), chromedp.SendKeys(chromedp.CSS(field), value),
			chromedp.Click(chromedp.CSS(`#submit-button`))); err != nil {
			return fmt.Errorf("%s (%s): %w", field, page(), err)
		}
		return nil
	}
	for attempt := 0; ; attempt++ {
		err := chromedp.Do(bctx, chromedp.Navigate(url))
		if err == nil {
			break
		}
		if attempt == 2 || !strings.Contains(err.Error(), "ERR_CERT_VERIFIER_CHANGED") {
			return fmt.Errorf("open %s: %w", url, err)
		}
		time.Sleep(500 * time.Millisecond)
	}
	// The page takes the code from the URL and goes on to the login;
	// it asks for the code only when the URL lacks it.
	wctx, c := context.WithTimeout(bctx, 20*time.Second)
	err := chromedp.Do(wctx, chromedp.WaitVisible(chromedp.CSS(`#user_code, #loginName`)))
	c()
	if err != nil {
		return fmt.Errorf("the device page (%s): %w", page(), err)
	}
	if asks, _ := chromedp.Run(bctx, chromedp.Evaluate[bool](`!!document.querySelector('#user_code')`)); asks {
		if err := fill(`#user_code`, userCode); err != nil {
			return err
		}
	}
	if err := fill(`#loginName`, login); err != nil {
		return err
	}
	if err := fill(`#password`, password); err != nil {
		return err
	}
	deadline := time.After(30 * time.Second)
	for {
		select {
		case <-done:
			return nil
		case <-deadline:
			return fmt.Errorf("the device sign-in did not finish (%s)", page())
		case <-time.After(300 * time.Millisecond):
			_, _ = chromedp.Run(bctx, chromedp.Evaluate[bool](`(function(){var b=[...document.querySelectorAll('button')].find(b=>/^(allow|approve|accept|skip)$/i.test(b.textContent.trim()));if(b&&!b.disabled){b.click();return true}return false})()`))
		}
	}
}
