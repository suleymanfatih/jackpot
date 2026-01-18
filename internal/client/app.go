package client

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"jackpot/internal/proto"

	"github.com/gdamore/tcell/v2"
	"github.com/gorilla/websocket"
	"github.com/rivo/tview"
)

type App struct {
	serverAddr string
	ascii      bool

	ui  *tview.Application
	grid *tview.Grid

	slotView  *tview.TextView
	chatView  *tview.TextView
	statusTop *tview.TextView
	statusBot *tview.TextView
	input     *tview.InputField

	connMu sync.Mutex
	conn   *websocket.Conn

	sessionID string
	balance   int
	peak      int
	nick      string

	animMu   sync.Mutex
	animStop chan struct{}
}

func NewApp(serverAddr string, ascii bool) (*App, error) {
	if !strings.HasPrefix(serverAddr, "wss://") {
		return nil, errors.New("server must be wss://")
	}

	ui := tview.NewApplication()

	a := &App{serverAddr: serverAddr, ascii: ascii, ui: ui}
	a.buildUI()
	return a, nil
}

func (a *App) Run() error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() {
		if err := a.connectAndLoop(ctx); err != nil {
			a.postStatus("DISCONNECTED", err.Error())
		}
	}()

	return a.ui.Run()
}

func (a *App) buildUI() {
	a.statusTop = tview.NewTextView().SetDynamicColors(true)
	a.statusBot = tview.NewTextView().SetDynamicColors(true)
	a.slotView = tview.NewTextView().SetDynamicColors(true).SetTextAlign(tview.AlignCenter)
	a.chatView = tview.NewTextView().SetDynamicColors(true)
	a.input = tview.NewInputField().SetLabel("> ")

	a.slotView.SetBorder(true).SetTitle(" JACKPOT ")
	a.chatView.SetBorder(true).SetTitle(" CHAT ")
	a.statusTop.SetBorder(true)
	a.statusBot.SetBorder(true)

	a.input.SetDoneFunc(func(key tcell.Key) {
		if key != tcell.KeyEnter {
			return
		}
		text := strings.TrimSpace(a.input.GetText())
		a.input.SetText("")
		if text == "" {
			return
		}
		a.handleInput(text)
	})

	a.grid = tview.NewGrid().
		SetRows(3, 0, 3, 1).
		SetColumns(0, 42).
		SetBorders(false)

	a.grid.AddItem(a.statusTop, 0, 0, 1, 2, 0, 0, false)
	a.grid.AddItem(a.slotView, 1, 0, 1, 1, 0, 0, true)
	a.grid.AddItem(a.chatView, 1, 1, 1, 1, 0, 0, false)
	a.grid.AddItem(a.statusBot, 2, 0, 1, 2, 0, 0, false)
	a.grid.AddItem(a.input, 3, 0, 1, 2, 0, 0, true)

	a.ui.SetRoot(a.grid, true)

	a.slotView.SetText(a.renderSlot([3]string{"-", "-", "-"}))
	a.postStatus("CONNECTING", a.serverAddr)
	a.postBottom("/spin  /rank  /balance  /nick <name>  /help")
}

func (a *App) handleInput(text string) {
	if strings.HasPrefix(text, "/") {
		parts := strings.Fields(text)
		cmd := strings.TrimPrefix(parts[0], "/")
		switch cmd {
		case "spin":
			a.sendSpin()
		case "rank":
			a.sendEnvelope(proto.TypeLeaderboardReq, proto.LeaderboardRequest{})
		case "balance":
			a.postStatus("BALANCE", fmt.Sprintf("balance=%d peak=%d", a.balance, a.peak))
		case "nick":
			if len(parts) >= 2 {
				a.nick = parts[1]
				_ = a.sendEnvelope(proto.TypeSetNick, proto.SetNick{Nick: a.nick})
			}
		case "help":
			a.postBottom("Komutlar: /spin /rank /balance /nick <name>")
		default:
			a.postBottom("Bilinmeyen komut: " + cmd)
		}
		return
	}
	a.sendEnvelope(proto.TypeChatSend, proto.ChatSend{Msg: text})
}

func (a *App) connectAndLoop(ctx context.Context) error {
	u, err := url.Parse(a.serverAddr)
	if err != nil {
		return err
	}

	dialer := websocket.Dialer{
		TLSClientConfig: a.tlsConfig(),
	}

	c, _, err := dialer.DialContext(ctx, u.String(), nil)
	if err != nil {
		return err
	}
	a.connMu.Lock()
	a.conn = c
	a.connMu.Unlock()

	// hello
	_ = a.sendEnvelope(proto.TypeHello, proto.Hello{Token: a.loadToken()})

	for {
		var env proto.Envelope
		if err := c.ReadJSON(&env); err != nil {
			return err
		}
		a.handleServer(env)
	}
}

func (a *App) handleServer(env proto.Envelope) {
	switch env.Type {
	case proto.TypeHelloAck:
		b, _ := json.Marshal(env.Data)
		var ack proto.HelloAck
		if json.Unmarshal(b, &ack) == nil {
			a.sessionID = ack.SessionID
			a.balance = ack.Balance
			a.peak = ack.PeakBalance
			a.nick = ack.Nick
			a.saveToken(ack.Token)
			a.postStatus("CONNECTED", fmt.Sprintf("nick=%s balance=%d peak=%d", a.nick, a.balance, a.peak))
		}
	case proto.TypeServerChallenge:
		b, _ := json.Marshal(env.Data)
		var ch proto.ServerChallenge
		if json.Unmarshal(b, &ch) == nil {
			if err := verifyServerChallenge(ch); err != nil {
				a.postStatus("SECURITY", "Server kimligi dogrulanamadi: "+err.Error())
				_ = a.closeConn()
			}
		}
	case proto.TypeChatBroadcast:
		b, _ := json.Marshal(env.Data)
		var m proto.ChatBroadcast
		if json.Unmarshal(b, &m) == nil {
			a.postChat(fmt.Sprintf("[gray]%s[-] [white]%s[-]", m.Nick, m.Msg))
		}
	case proto.TypeSpinResult:
		b, _ := json.Marshal(env.Data)
		var r proto.SpinResult
		if json.Unmarshal(b, &r) == nil {
			a.stopAnim()
			a.balance = r.NewBalance
			a.peak = r.PeakBalance
			a.ui.QueueUpdateDraw(func() {
				a.slotView.SetText(a.renderSlot([3]string{r.Symbols[0], r.Symbols[1], r.Symbols[2]}))
			})
			if r.Payout > 0 {
				a.postStatus("WIN", fmt.Sprintf("+%d  balance=%d peak=%d", r.Payout, a.balance, a.peak))
			} else {
				a.postStatus("LOSE", fmt.Sprintf("-%d  balance=%d peak=%d", 10, a.balance, a.peak))
			}
			if r.Nudge != "" {
				a.postBottom("NUDGE: " + r.Nudge)
			}
		}
	case proto.TypeLeaderboard:
		b, _ := json.Marshal(env.Data)
		var lb proto.Leaderboard
		if json.Unmarshal(b, &lb) == nil {
			var lines []string
			for i, e := range lb.Top {
				lines = append(lines, fmt.Sprintf("%2d) %-16s %d", i+1, e.Nick, e.PeakBalance))
			}
			a.postBottom("RANK:\n" + strings.Join(lines, "\n"))
		}
	case proto.TypeError:
		b, _ := json.Marshal(env.Data)
		var e proto.Error
		if json.Unmarshal(b, &e) == nil {
			a.postBottom("ERR: " + e.Msg)
		}
	}
}

func (a *App) sendSpin() {
	if a.sessionID == "" {
		return
	}
	a.startAnim()
	a.sendEnvelope(proto.TypeSpinRequest, proto.SpinRequest{SessionID: a.sessionID, Nonce: randNonce(), TS: time.Now().Unix()})
}

func (a *App) sendEnvelope(typ string, data any) error {
	a.connMu.Lock()
	c := a.conn
	a.connMu.Unlock()
	if c == nil {
		return errors.New("not connected")
	}
	return c.WriteJSON(proto.Envelope{Type: typ, Data: data})
}

func (a *App) closeConn() error {
	a.connMu.Lock()
	defer a.connMu.Unlock()
	if a.conn == nil {
		return nil
	}
	err := a.conn.Close()
	a.conn = nil
	return err
}

func (a *App) startAnim() {
	a.animMu.Lock()
	defer a.animMu.Unlock()
	if a.animStop != nil {
		return
	}
	stop := make(chan struct{})
	a.animStop = stop

	go func() {
		frames := [][3]string{
			{"CHERRY", "LEMON", "BAR"},
			{"LEMON", "BAR", "SEVEN"},
			{"BAR", "SEVEN", "STAR"},
			{"SEVEN", "STAR", "CHERRY"},
			{"STAR", "CHERRY", "LEMON"},
		}
		i := 0
		t := time.NewTicker(90 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				f := frames[i%len(frames)]
				i++
				a.ui.QueueUpdateDraw(func() {
					a.slotView.SetText(a.renderSlot(f))
				})
			}
		}
	}()
}

func (a *App) stopAnim() {
	a.animMu.Lock()
	defer a.animMu.Unlock()
	if a.animStop != nil {
		close(a.animStop)
		a.animStop = nil
	}
}

func (a *App) renderSlot(s [3]string) string {
	// Colorful, but keep it simple and readable.
	c := func(sym string) string {
		switch sym {
		case "CHERRY":
			return "[red::b]CHERRY[-]"
		case "LEMON":
			return "[yellow::b]LEMON[-]"
		case "BAR":
			return "[white::b]BAR[-]"
		case "SEVEN":
			return "[cyan::b]SEVEN[-]"
		case "STAR":
			return "[green::b]STAR[-]"
		default:
			return "[gray]----[-]"
		}
	}
	return fmt.Sprintf("\n\n   %s\n\n   %s\n\n   %s\n\n", c(s[0]), c(s[1]), c(s[2]))
}

func (a *App) postChat(line string) {
	a.ui.QueueUpdateDraw(func() {
		fmt.Fprintln(a.chatView, line)
	})
}

func (a *App) postStatus(tag, msg string) {
	a.ui.QueueUpdateDraw(func() {
		a.statusTop.SetText(fmt.Sprintf("[white::b]%s[-]  [gray]%s[-]", tag, msg))
	})
}

func (a *App) postBottom(msg string) {
	a.ui.QueueUpdateDraw(func() {
		a.statusBot.SetText("[gray]" + msg + "[-]")
	})
}

func (a *App) tokenPath() string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".jackpot", "token")
}

func (a *App) loadToken() string {
	b, err := os.ReadFile(a.tokenPath())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (a *App) saveToken(tok string) {
	p := a.tokenPath()
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	_ = os.WriteFile(p, []byte(tok), 0o600)
}

func randNonce() string {
	b := make([]byte, 18)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (a *App) tlsConfig() *tls.Config {
	pin := PinnedTLSCertFingerprintB64
	return &tls.Config{
		InsecureSkipVerify: true, // we verify manually via pin
		VerifyPeerCertificate: func(rawCerts [][]byte, verifiedChains [][]*x509.Certificate) error {
			if pin == "CHANGE_ME" || pin == "" {
				return errors.New("TLS cert pin is not configured")
			}
			if len(rawCerts) == 0 {
				return errors.New("no server cert")
			}
			sum := sha256.Sum256(rawCerts[0])
			got := base64.StdEncoding.EncodeToString(sum[:])
			if got != pin {
				return fmt.Errorf("tls pin mismatch (got %s)", got)
			}
			return nil
		},
	}
}

func verifyServerChallenge(ch proto.ServerChallenge) error {
	pubB64 := PinnedEd25519PublicKeyB64
	if pubB64 == "CHANGE_ME" || pubB64 == "" {
		return errors.New("server pubkey pin is not configured")
	}
	pubRaw, err := base64.StdEncoding.DecodeString(pubB64)
	if err != nil {
		return err
	}
	if len(pubRaw) != ed25519.PublicKeySize {
		return errors.New("bad server pubkey")
	}
	sig, err := base64.StdEncoding.DecodeString(ch.SigB64)
	if err != nil {
		return err
	}
	if !ed25519.Verify(ed25519.PublicKey(pubRaw), []byte(ch.Challenge), sig) {
		return errors.New("invalid signature")
	}
	return nil
}
