package usage

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// codexAuthMaxBytes is the largest auth.json read; a larger one is not a
// sign-in Codex wrote.
const codexAuthMaxBytes = 1 << 20

// present is whether a JSON field holds anything but null or "". It keeps
// no bytes of the value.
type present bool

func (p *present) UnmarshalJSON(b []byte) error {
	v := string(bytes.TrimSpace(b))
	*p = present(v != "null" && v != `""`)
	return nil
}

// codexAuthFile is the part of a Codex home's auth.json Marshal reads. It
// has no field for any token Codex sends: the access and refresh tokens are
// never decoded, and the id_token is decoded in memory by readCodexAccount
// and dropped.
type codexAuthFile struct {
	AuthMode    string  `json:"auth_mode"`
	APIKey      present `json:"OPENAI_API_KEY"` // presence only
	LastRefresh string  `json:"last_refresh"`
	Tokens      struct {
		IDToken string `json:"id_token"`
	} `json:"tokens"`
}

// codexAccount is who a Codex home is signed in as, as far as the display
// needs it.
type codexAccount struct {
	SignedIn, APIKey bool
	Email            string    // masked by MaskEmail
	Plan             string    // raw chatgpt_plan_type
	PlanAt           time.Time // last_refresh
	ActiveUntil      time.Time // chatgpt_subscription_active_until; zero unknown
	// identity is a digest of the id_token's user and workspace ids, ""
	// when the token names no user. It only tells two homes signed in as
	// the same account apart in memory; it is never shown, logged or kept.
	identity [sha256.Size]byte
	hasID    bool
}

// readCodexAccount reads home's auth.json: the sign-in mode, and from the
// id_token's claims the email (masked here, at once) and the ChatGPT plan.
// This is the Marshal process reading its own user's file to label the
// account on the Board; workers are still forbidden to read auth.json
// (outside_reads.go). The file must be a regular file of at most 1 MiB.
func readCodexAccount(home string) codexAccount {
	var acct codexAccount
	path := filepath.Join(home, "auth.json")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > codexAuthMaxBytes {
		return acct
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) > codexAuthMaxBytes {
		return acct
	}
	var auth codexAuthFile
	if json.Unmarshal(data, &auth) != nil {
		return acct
	}
	mode := strings.TrimSpace(auth.AuthMode)
	acct.APIKey = mode == "apikey" || bool(auth.APIKey)
	if acct.APIKey || (mode != "chatgpt" && mode != "") {
		return acct
	}
	claims, ok := decodeCodexIDToken(auth.Tokens.IDToken)
	if !ok {
		return acct
	}
	// An older auth.json has no auth_mode; a decodable id_token and no API
	// key is then a ChatGPT sign-in.
	acct.SignedIn = true
	acct.Email = MaskEmail(claims.Email)
	acct.Plan = strings.TrimSpace(claims.Auth.Plan)
	acct.ActiveUntil = codexUntil(claims.Auth.Until)
	acct.identity, acct.hasID = claims.identity()
	if at, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(auth.LastRefresh)); err == nil {
		acct.PlanAt = at
	}
	return acct
}

// codexIDClaims are the only id_token claims read.
type codexIDClaims struct {
	Email   string `json:"email"`
	Subject string `json:"sub"`
	Auth    struct {
		Plan      string          `json:"chatgpt_plan_type"`
		Until     json.RawMessage `json:"chatgpt_subscription_active_until"`
		UserID    string          `json:"chatgpt_user_id"`
		OldUserID string          `json:"user_id"`
		AccountID string          `json:"chatgpt_account_id"`
	} `json:"https://api.openai.com/auth"`
}

// identity is a digest of who the token signs in as: the user (the ChatGPT
// user id, else the subject) and the workspace. ok is false when the token
// names no user, so two unnamed sign-ins never count as the same.
func (c codexIDClaims) identity() ([sha256.Size]byte, bool) {
	user := strings.TrimSpace(c.Auth.UserID)
	if user == "" {
		user = strings.TrimSpace(c.Auth.OldUserID)
	}
	if user == "" {
		user = strings.TrimSpace(c.Subject)
	}
	if user == "" {
		return [sha256.Size]byte{}, false
	}
	return sha256.Sum256([]byte("codex-account\x00" + user + "\x00" + strings.TrimSpace(c.Auth.AccountID))), true
}

// decodeCodexIDToken decodes the middle segment of a three-part token. Nothing
// is verified: the claims only label the account on the Board.
func decodeCodexIDToken(token string) (codexIDClaims, bool) {
	var claims codexIDClaims
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 || parts[1] == "" {
		return claims, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil || json.Unmarshal(payload, &claims) != nil {
		return codexIDClaims{}, false
	}
	return claims, true
}

// codexUntil is an RFC 3339 string or epoch seconds as a time; zero for
// anything else.
func codexUntil(raw json.RawMessage) time.Time {
	v := strings.TrimSpace(string(raw))
	if v == "" || v == "null" {
		return time.Time{}
	}
	if s, err := strconv.Unquote(v); err == nil {
		if at, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return at
		}
		return time.Time{}
	}
	if n, err := strconv.ParseFloat(v, 64); err == nil && n > 0 && n < 1e11 {
		return time.Unix(int64(n), 0)
	}
	return time.Time{}
}
