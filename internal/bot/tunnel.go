package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"jarvis-bot/internal/i18n"
)

// A cloudflared quick tunnel gets a new random *.trycloudflare.com hostname on
// every start. Instead of pasting it into WEBAPP_URL by hand, the bot can ask
// cloudflared for it: run cloudflared with --metrics <addr> and set
// WEBAPP_TUNNEL_METRICS=http://<addr>; GET /quicktunnel returns
// {"hostname": "..."}. The tunnel may restart (new hostname) while the bot keeps
// running, so watchTunnel keeps polling and re-points the menu button.

const (
	tunnelRetryEvery = 2 * time.Second // until the first hostname shows up
	tunnelCheckEvery = time.Minute     // afterwards, to catch tunnel restarts
)

// quickTunnelURL asks cloudflared's metrics server for the current public URL.
func quickTunnelURL(ctx context.Context, metricsURL string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(metricsURL, "/")+"/quicktunnel", nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("quicktunnel: HTTP %d", resp.StatusCode)
	}
	var body struct {
		Hostname string `json:"hostname"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return "", fmt.Errorf("quicktunnel: %w", err)
	}
	if body.Hostname == "" {
		return "", fmt.Errorf("quicktunnel: no hostname yet")
	}
	return "https://" + body.Hostname, nil
}

// watchTunnel keeps b.webURL in sync with the quick tunnel's hostname until ctx
// is done, updating the bot's menu button whenever it changes.
func (b *Bot) watchTunnel(ctx context.Context, metricsURL string) {
	wait := time.Duration(0)
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		u, err := quickTunnelURL(ctx, metricsURL)
		if err != nil {
			if b.appURL() == "" {
				wait = tunnelRetryEvery
			} else {
				logger().Warn("tunnel lookup failed, keeping current URL", "url", b.appURL(), "err", err)
				wait = tunnelCheckEvery
			}
			continue
		}
		wait = tunnelCheckEvery
		if u == b.appURL() {
			continue
		}
		b.webURL.Store(u)
		logger().Info("tunnel: Mini App URL changed", "url", u)
		if err := b.tg.SetMenuButton(i18n.T(i18n.Default, "menu.button"), u); err != nil {
			logger().Warn("menu button", "err", err)
		}
	}
}
