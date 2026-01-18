package server

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"jackpot/internal/proto"

	"github.com/gorilla/websocket"
	_ "modernc.org/sqlite"
)

const (
	dailyAllowance = 200
	spinCost       = 10
)

type Hub struct {
	ed25519 ed25519.PrivateKey
	db      *sql.DB

	mu      sync.Mutex
	clients map[*client]struct{}
}

type client struct {
	conn *websocket.Conn
	user *User

	sessionID string

	// anti-replay
	nonceMu sync.Mutex
	nonces  map[string]time.Time

	// nudge
	spinMu    sync.Mutex
	spinTimes []time.Time
}

type User struct {
	ID           int64
	TokenHashB64 string
	Nick         string
	Balance      int
	PeakBalance  int
	DailyAt      time.Time
}

var upgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	CheckOrigin: func(r *http.Request) bool {
		return true
	},
}

func NewHub(dbPath string, ed ed25519.PrivateKey) (*Hub, error) {
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, err
	}
	if err := initSchema(db); err != nil {
		return nil, err
	}

	return &Hub{
		ed25519: ed,
		db:      db,
		clients: map[*client]struct{}{},
	}, nil
}

func (h *Hub) WSHandler(w http.ResponseWriter, r *http.Request) {
	c, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("ws upgrade: %v", err)
		return
	}

	cl := &client{conn: c, nonces: map[string]time.Time{}}
	defer func() {
		h.mu.Lock()
		delete(h.clients, cl)
		h.mu.Unlock()
		_ = c.Close()
	}()

	// First message must be hello.
	var env proto.Envelope
	if err := c.ReadJSON(&env); err != nil {
		return
	}
	if env.Type != proto.TypeHello {
		_ = c.WriteJSON(proto.Envelope{Type: proto.TypeError, Data: proto.Error{Msg: "expected hello"}})
		return
	}

	b, _ := json.Marshal(env.Data)
	var hello proto.Hello
	if err := json.Unmarshal(b, &hello); err != nil {
		_ = c.WriteJSON(proto.Envelope{Type: proto.TypeError, Data: proto.Error{Msg: "bad hello"}})
		return
	}

	token := strings.TrimSpace(hello.Token)
	if token == "" {
		token = randomToken(32)
	}
	tokenHashB64 := hashToken(token)

	user, err := h.loadOrCreateUser(r.Context(), tokenHashB64)
	if err != nil {
		_ = c.WriteJSON(proto.Envelope{Type: proto.TypeError, Data: proto.Error{Msg: "server db error"}})
		return
	}
	if strings.TrimSpace(hello.Nick) != "" {
		user.Nick = sanitizeNick(hello.Nick)
		_ = h.setNick(r.Context(), user.ID, user.Nick)
	}

	cl.user = user
	cl.sessionID = randomToken(18)

	h.mu.Lock()
	h.clients[cl] = struct{}{}
	h.mu.Unlock()

	// daily reset check on connect
	if err := h.ensureDaily(r.Context(), user); err != nil {
		log.Printf("daily reset: %v", err)
	}

	ack := proto.HelloAck{
		Token:        token,
		SessionID:    cl.sessionID,
		Nick:         user.Nick,
		Balance:      user.Balance,
		PeakBalance:  user.PeakBalance,
		DailyResetAt: nextResetAt(user.DailyAt).Unix(),
	}
	_ = c.WriteJSON(proto.Envelope{Type: proto.TypeHelloAck, Data: ack})

	challenge := randomToken(24)
	sig := ed25519.Sign(h.ed25519, []byte(challenge))
	_ = c.WriteJSON(proto.Envelope{Type: proto.TypeServerChallenge, Data: proto.ServerChallenge{Challenge: challenge, SigB64: base64.StdEncoding.EncodeToString(sig)}})

	// Reader loop
	for {
		var in proto.Envelope
		if err := c.ReadJSON(&in); err != nil {
			return
		}
		switch in.Type {
		case proto.TypeChatSend:
			h.handleChatSend(r.Context(), cl, in.Data)
		case proto.TypeSetNick:
			h.handleSetNick(r.Context(), cl, in.Data)
		case proto.TypeSpinRequest:
			h.handleSpin(r.Context(), cl, in.Data)
		case proto.TypeLeaderboardReq:
			h.handleLeaderboard(r.Context(), cl)
		default:
			_ = c.WriteJSON(proto.Envelope{Type: proto.TypeError, Data: proto.Error{Msg: "unknown message"}})
		}
	}
}

func (h *Hub) handleSetNick(ctx context.Context, cl *client, data any) {
	b, _ := json.Marshal(data)
	var m proto.SetNick
	if err := json.Unmarshal(b, &m); err != nil {
		return
	}
	nick := sanitizeNick(m.Nick)
	if nick == "" {
		return
	}
	cl.user.Nick = nick
	_ = h.setNick(ctx, cl.user.ID, nick)

	out := proto.Envelope{Type: proto.TypeChatBroadcast, Data: proto.ChatBroadcast{Nick: "system", Msg: nick + " ismini kullanmaya basladi.", TS: time.Now().Unix()}}
	// broadcast
	h.mu.Lock()
	defer h.mu.Unlock()
	for other := range h.clients {
		_ = other.conn.WriteJSON(out)
	}
}

func (h *Hub) handleChatSend(ctx context.Context, cl *client, data any) {
	b, _ := json.Marshal(data)
	var m proto.ChatSend
	if err := json.Unmarshal(b, &m); err != nil {
		return
	}
	msg := sanitizeChat(m.Msg)
	if msg == "" {
		return
	}
	out := proto.Envelope{Type: proto.TypeChatBroadcast, Data: proto.ChatBroadcast{Nick: cl.user.Nick, Msg: msg, TS: time.Now().Unix()}}

	h.mu.Lock()
	defer h.mu.Unlock()
	for other := range h.clients {
		_ = other.conn.WriteJSON(out)
	}
}

func (h *Hub) handleLeaderboard(ctx context.Context, cl *client) {
	top, err := h.topPeak(ctx, 20)
	if err != nil {
		return
	}
	_ = cl.conn.WriteJSON(proto.Envelope{Type: proto.TypeLeaderboard, Data: proto.Leaderboard{Top: top}})
}

func (h *Hub) handleSpin(ctx context.Context, cl *client, data any) {
	b, _ := json.Marshal(data)
	var req proto.SpinRequest
	if err := json.Unmarshal(b, &req); err != nil {
		return
	}
	if req.SessionID != cl.sessionID {
		return
	}
	if !cl.acceptNonce(req.Nonce) {
		return
	}

	if err := h.ensureDaily(ctx, cl.user); err != nil {
		return
	}
	if cl.user.Balance < spinCost {
		_ = cl.conn.WriteJSON(proto.Envelope{Type: proto.TypeError, Data: proto.Error{Msg: "insufficient balance"}})
		return
	}

	// debit
	cl.user.Balance -= spinCost

	symbols := spinSymbols()
	payout := payoutFor(symbols)
	cl.user.Balance += payout
	if cl.user.Balance > cl.user.PeakBalance {
		cl.user.PeakBalance = cl.user.Balance
	}

	if err := h.updateBalance(ctx, cl.user); err != nil {
		return
	}

	nudge := cl.maybeNudge()
	res := proto.SpinResult{Symbols: symbols, Payout: payout, NewBalance: cl.user.Balance, PeakBalance: cl.user.PeakBalance, Nudge: nudge}
	_ = cl.conn.WriteJSON(proto.Envelope{Type: proto.TypeSpinResult, Data: res})
}

func (c *client) acceptNonce(nonce string) bool {
	nonce = strings.TrimSpace(nonce)
	if nonce == "" {
		return false
	}
	c.nonceMu.Lock()
	defer c.nonceMu.Unlock()
	if _, ok := c.nonces[nonce]; ok {
		return false
	}
	c.nonces[nonce] = time.Now()
	// prune old
	if len(c.nonces) > 2000 {
		cut := time.Now().Add(-10 * time.Minute)
		for k, v := range c.nonces {
			if v.Before(cut) {
				delete(c.nonces, k)
			}
		}
	}
	return true
}

func (c *client) maybeNudge() string {
	now := time.Now()
	c.spinMu.Lock()
	defer c.spinMu.Unlock()
	c.spinTimes = append(c.spinTimes, now)
	cut := now.Add(-5 * time.Minute)
	j := 0
	for ; j < len(c.spinTimes); j++ {
		if c.spinTimes[j].After(cut) {
			break
		}
	}
	if j > 0 {
		c.spinTimes = c.spinTimes[j:]
	}
	if len(c.spinTimes) >= 30 {
		return "Son 5 dakikada cok fazla spin attin. 2 dk mola vermek ister misin?"
	}
	if len(c.spinTimes) >= 15 {
		return "Hizli gidiyorsun. Biraz yavaslayip nefes almak iyi gelebilir."
	}
	return ""
}

func randomToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return base64.StdEncoding.EncodeToString(sum[:])
}

func sanitizeNick(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "anon"
	}
	if len(s) > 16 {
		s = s[:16]
	}
	// keep it simple
	out := make([]rune, 0, len(s))
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		return "anon"
	}
	return string(out)
}

func sanitizeChat(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if len(s) > 240 {
		s = s[:240]
	}
	// strip control chars
	out := strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(out)
}

func initSchema(db *sql.DB) error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS users (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			token_hash_b64 TEXT NOT NULL UNIQUE,
			nick TEXT NOT NULL,
			balance INTEGER NOT NULL,
			peak_balance INTEGER NOT NULL,
			daily_granted_at INTEGER NOT NULL,
			created_at INTEGER NOT NULL,
			last_seen_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_users_peak ON users(peak_balance DESC);
	`)
	return err
}

func (h *Hub) loadOrCreateUser(ctx context.Context, tokenHashB64 string) (*User, error) {
	row := h.db.QueryRowContext(ctx, `SELECT id, token_hash_b64, nick, balance, peak_balance, daily_granted_at FROM users WHERE token_hash_b64 = ?`, tokenHashB64)
	var u User
	var dailyAtUnix int64
	err := row.Scan(&u.ID, &u.TokenHashB64, &u.Nick, &u.Balance, &u.PeakBalance, &dailyAtUnix)
	if err == nil {
		u.DailyAt = time.Unix(dailyAtUnix, 0)
		_ = h.touch(ctx, u.ID)
		return &u, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	now := time.Now()
	dailyAt := startOfDay(now)
	res, err := h.db.ExecContext(ctx, `INSERT INTO users(token_hash_b64, nick, balance, peak_balance, daily_granted_at, created_at, last_seen_at) VALUES(?,?,?,?,?,?,?)`, tokenHashB64, "anon", dailyAllowance, dailyAllowance, dailyAt.Unix(), now.Unix(), now.Unix())
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return &User{ID: id, TokenHashB64: tokenHashB64, Nick: "anon", Balance: dailyAllowance, PeakBalance: dailyAllowance, DailyAt: dailyAt}, nil
}

func (h *Hub) touch(ctx context.Context, userID int64) error {
	_, err := h.db.ExecContext(ctx, `UPDATE users SET last_seen_at = ? WHERE id = ?`, time.Now().Unix(), userID)
	return err
}

func (h *Hub) setNick(ctx context.Context, userID int64, nick string) error {
	_, err := h.db.ExecContext(ctx, `UPDATE users SET nick = ? WHERE id = ?`, nick, userID)
	return err
}

func (h *Hub) ensureDaily(ctx context.Context, u *User) error {
	now := time.Now()
	today := startOfDay(now)
	if u.DailyAt.Equal(today) {
		return nil
	}
	u.Balance = dailyAllowance
	if u.Balance > u.PeakBalance {
		u.PeakBalance = u.Balance
	}
	u.DailyAt = today
	_, err := h.db.ExecContext(ctx, `UPDATE users SET balance = ?, peak_balance = ?, daily_granted_at = ? WHERE id = ?`, u.Balance, u.PeakBalance, u.DailyAt.Unix(), u.ID)
	return err
}

func (h *Hub) updateBalance(ctx context.Context, u *User) error {
	_, err := h.db.ExecContext(ctx, `UPDATE users SET balance = ?, peak_balance = ?, last_seen_at = ? WHERE id = ?`, u.Balance, u.PeakBalance, time.Now().Unix(), u.ID)
	return err
}

func (h *Hub) topPeak(ctx context.Context, n int) ([]proto.LeaderboardEntry, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT nick, peak_balance FROM users ORDER BY peak_balance DESC, last_seen_at DESC LIMIT ?`, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []proto.LeaderboardEntry
	for rows.Next() {
		var e proto.LeaderboardEntry
		if err := rows.Scan(&e.Nick, &e.PeakBalance); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

func startOfDay(t time.Time) time.Time {
	loc := t.Location()
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, loc)
}

func nextResetAt(dailyAt time.Time) time.Time {
	return dailyAt.Add(24 * time.Hour)
}

func LogRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.Printf("%s %s %s", r.RemoteAddr, r.Method, r.URL.Path)
		next.ServeHTTP(w, r)
	})
}
