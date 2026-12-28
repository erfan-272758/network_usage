package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"time"

	"github.com/erfan-272758/network_usage/internal/units"
)

// SendPhoto uploads a picture with an HTML caption.
func (c *Client) SendPhoto(ctx context.Context, chatID int64, photo []byte, caption string, markup Markup) error {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	_ = w.WriteField("chat_id", strconv.FormatInt(chatID, 10))
	_ = w.WriteField("caption", units.RTLLines(caption))
	_ = w.WriteField("parse_mode", "HTML")
	if markup != nil {
		m, err := json.Marshal(markup)
		if err != nil {
			return err
		}
		_ = w.WriteField("reply_markup", string(m))
	}
	f, err := w.CreateFormFile("photo", "photo.jpg")
	if err != nil {
		return err
	}
	_, _ = f.Write(photo)
	if err := w.Close(); err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", c.api+"/bot"+c.token+"/sendPhoto", &body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := c.hc.Do(req)
	if err != nil {
		return errors.New(redact(err.Error(), c.token))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var env struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
		ErrorCode   int    `json:"error_code"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return fmt.Errorf("telegram sendPhoto: HTTP %d", resp.StatusCode)
	}
	if !env.OK {
		return &APIError{Code: env.ErrorCode, Description: env.Description}
	}
	return nil
}
