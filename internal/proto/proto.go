package proto

// Event types are simple strings so other languages can implement clients later.
const (
	TypeHello           = "hello"
	TypeHelloAck        = "hello_ack"
	TypeServerChallenge = "server_challenge"
	TypeChatSend        = "chat_send"
	TypeChatBroadcast   = "chat_broadcast"
	TypeSetNick         = "set_nick"
	TypeSpinRequest     = "spin_request"
	TypeSpinResult      = "spin_result"
	TypeLeaderboardReq  = "leaderboard_request"
	TypeLeaderboard     = "leaderboard"
	TypeError           = "error"
)

type Envelope struct {
	Type string `json:"type"`
	Data any    `json:"data"`
}

type Hello struct {
	Token string `json:"token,omitempty"`
	Nick  string `json:"nick,omitempty"`
}

type HelloAck struct {
	Token        string `json:"token"`
	SessionID    string `json:"session_id"`
	Nick         string `json:"nick"`
	Balance      int    `json:"balance"`
	PeakBalance  int    `json:"peak_balance"`
	DailyResetAt int64  `json:"daily_reset_at"`
}

type ServerChallenge struct {
	Challenge string `json:"challenge"`
	SigB64    string `json:"sig_b64"`
}

type ChatSend struct {
	Msg string `json:"msg"`
}

type ChatBroadcast struct {
	Nick string `json:"nick"`
	Msg  string `json:"msg"`
	TS   int64  `json:"ts"`
}

type SetNick struct {
	Nick string `json:"nick"`
}

type SpinRequest struct {
	SessionID string `json:"session_id"`
	Nonce     string `json:"nonce"`
	TS        int64  `json:"ts"`
}

type SpinResult struct {
	Symbols     []string `json:"symbols"`
	Payout      int      `json:"payout"`
	NewBalance  int      `json:"new_balance"`
	PeakBalance int      `json:"peak_balance"`
	Nudge       string   `json:"nudge,omitempty"`
}

type LeaderboardRequest struct{}

type Leaderboard struct {
	Top []LeaderboardEntry `json:"top"`
}

type LeaderboardEntry struct {
	Nick        string `json:"nick"`
	PeakBalance int    `json:"peak_balance"`
}

type Error struct {
	Msg string `json:"msg"`
}
