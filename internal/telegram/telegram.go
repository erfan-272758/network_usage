// Package telegram is a minimal Telegram Bot API client (long polling).
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/erfan-272758/network_usage/internal/units"
)

// Client calls the Bot API, optionally through an HTTP proxy.
type Client struct {
	api   string
	token string
	hc    *http.Client
}

// New builds a client for the Bot API at api. proxy may be empty.
func New(api, token, proxy string) (*Client, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	if proxy != "" {
		u, err := url.Parse(proxy)
		if err != nil {
			return nil, err
		}
		tr.Proxy = http.ProxyURL(u)
	}
	return &Client{api: api, token: token, hc: &http.Client{Transport: tr}}, nil
}

// Update is an incoming event.
type Update struct {
	UpdateID      int64     `json:"update_id"`
	Message       *Message  `json:"message"`
	CallbackQuery *Callback `json:"callback_query"`
}

// Message is a chat message.
type Message struct {
	MessageID int64  `json:"message_id"`
	From      *User  `json:"from"`
	Chat      Chat   `json:"chat"`
	Text      string `json:"text"`
	// Contact is set when the user shares a phone number.
	Contact *Contact `json:"contact"`
}

// Contact is a shared phone contact.
type Contact struct {
	PhoneNumber string `json:"phone_number"`
}

// Chat identifies a conversation.
type Chat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"`
}

// User is a Telegram user.
type User struct {
	ID int64 `json:"id"`
}

// Callback is an inline-button press.
type Callback struct {
	ID      string   `json:"id"`
	From    User     `json:"from"`
	Message *Message `json:"message"`
	Data    string   `json:"data"`
}

// Button is an inline keyboard button.
type Button struct {
	Text string `json:"text"`
	Data string `json:"callback_data,omitempty"`
	URL  string `json:"url,omitempty"`
}

// Markup is an inline or reply keyboard.
type Markup map[string]any

// Inline builds an inline keyboard from rows of buttons.
func Inline(rows ...[]Button) Markup { return Markup{"inline_keyboard": rows} }

// Reply builds a persistent reply keyboard.
func Reply(rows ...[]string) Markup {
	var rr [][]map[string]string
	for _, r := range rows {
		var row []map[string]string
		for _, t := range r {
			row = append(row, map[string]string{"text": t})
		}
		rr = append(rr, row)
	}
	return Markup{"keyboard": rr, "resize_keyboard": true, "is_persistent": true}
}

// AskContact builds a one-time keyboard whose only button shares the user's own
// phone number.
func AskContact(label string) Markup {
	return Markup{
		"keyboard":        [][]map[string]any{{{"text": label, "request_contact": true}}},
		"resize_keyboard": true, "one_time_keyboard": true,
	}
}

// RemoveKeyboard hides the reply keyboard.
func RemoveKeyboard() Markup { return Markup{"remove_keyboard": true} }

// APIError is a Bot API failure.
type APIError struct {
	Code        int
	Description string
}

func (e *APIError) Error() string { return fmt.Sprintf("telegram %d: %s", e.Code, e.Description) }

func (c *Client) call(ctx context.Context, method string, params any, out any, timeout time.Duration) error {
	b, _ := json.Marshal(params)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", c.api+"/bot"+c.token+"/"+method, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return errors.New(redact(err.Error(), c.token))
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	var env struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		Description string          `json:"description"`
		ErrorCode   int             `json:"error_code"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return fmt.Errorf("telegram %s: HTTP %d", method, resp.StatusCode)
	}
	if !env.OK {
		return &APIError{Code: env.ErrorCode, Description: env.Description}
	}
	if out != nil {
		return json.Unmarshal(env.Result, out)
	}
	return nil
}

func redact(s, token string) string {
	for i := 0; i+len(token) <= len(s); i++ {
		if s[i:i+len(token)] == token {
			s = s[:i] + "<token>" + s[i+len(token):]
		}
	}
	return s
}

// GetUpdates long-polls for updates.
func (c *Client) GetUpdates(ctx context.Context, offset int64, timeoutSec int) ([]Update, error) {
	var ups []Update
	err := c.call(ctx, "getUpdates", map[string]any{
		"offset": offset, "timeout": timeoutSec,
		"allowed_updates": []string{"message", "callback_query"},
	}, &ups, time.Duration(timeoutSec+15)*time.Second)
	return ups, err
}

// Send sends an HTML message.
func (c *Client) Send(ctx context.Context, chatID int64, text string, markup Markup) (int64, error) {
	p := map[string]any{"chat_id": chatID, "text": units.RTLLines(text), "parse_mode": "HTML", "disable_web_page_preview": true}
	if markup != nil {
		p["reply_markup"] = markup
	}
	var m Message
	err := c.call(ctx, "sendMessage", p, &m, 30*time.Second)
	var ae *APIError
	if errors.As(err, &ae) && ae.Code == 400 && hasURLButton(markup) {
		// Telegram refuses some addresses (localhost, single-label hosts) as
		// button targets. Deliver the message with the link as text instead.
		var links string
		p["reply_markup"], links = withoutURLButtons(markup)
		p["text"] = units.RTLLines(text) + links
		err = c.call(ctx, "sendMessage", p, &m, 30*time.Second)
	}
	return m.MessageID, err
}

// Edit replaces a message's text and inline keyboard.
func (c *Client) Edit(ctx context.Context, chatID, msgID int64, text string, markup Markup) error {
	p := map[string]any{"chat_id": chatID, "message_id": msgID, "text": units.RTLLines(text), "parse_mode": "HTML", "disable_web_page_preview": true}
	if markup != nil {
		p["reply_markup"] = markup
	}
	return c.call(ctx, "editMessageText", p, nil, 30*time.Second)
}

// Delete removes a message (used to wipe the user's OTP message).
func (c *Client) Delete(ctx context.Context, chatID, msgID int64) error {
	return c.call(ctx, "deleteMessage", map[string]any{"chat_id": chatID, "message_id": msgID}, nil, 15*time.Second)
}

// Answer acknowledges a callback query.
func (c *Client) Answer(ctx context.Context, id, text string) error {
	return c.call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": id, "text": text}, nil, 15*time.Second)
}

// SetCommands registers the slash-command menu.
func (c *Client) SetCommands(ctx context.Context, cmds [][2]string) error {
	var list []map[string]string
	for _, x := range cmds {
		list = append(list, map[string]string{"command": x[0], "description": x[1]})
	}
	return c.call(ctx, "setMyCommands", map[string]any{"commands": list}, nil, 15*time.Second)
}

// Me checks the token.
func (c *Client) Me(ctx context.Context) (string, error) {
	var u struct {
		Username string `json:"username"`
	}
	err := c.call(ctx, "getMe", map[string]any{}, &u, 15*time.Second)
	return u.Username, err
}

func hasURLButton(m Markup) bool {
	rows, _ := m["inline_keyboard"].([][]Button)
	for _, r := range rows {
		for _, b := range r {
			if b.URL != "" {
				return true
			}
		}
	}
	return false
}

// withoutURLButtons drops URL buttons and returns them as lines of text.
func withoutURLButtons(m Markup) (Markup, string) {
	rows, _ := m["inline_keyboard"].([][]Button)
	kept := [][]Button{}
	var links string
	for _, r := range rows {
		var row []Button
		for _, b := range r {
			if b.URL == "" {
				row = append(row, b)
				continue
			}
			links += "\n" + html.EscapeString(b.Text) + ": " + html.EscapeString(b.URL)
		}
		if len(row) > 0 {
			kept = append(kept, row)
		}
	}
	return Markup{"inline_keyboard": kept}, links
}
