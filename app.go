package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"sync"
	"time"
)

const maxRequestBody = 10 << 20

type Config struct {
	BaseURL     string
	APIPassword string
	HTTPClient  *http.Client
}

type App struct {
	store  *Store
	config Config
}

func NewApp(store *Store, config Config) *App {
	config.BaseURL = strings.TrimRight(config.BaseURL, "/")
	if config.HTTPClient == nil {
		config.HTTPClient = &http.Client{Timeout: 35 * time.Second}
	}
	return &App{store: store, config: config}
}

func (a *App) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/accounts", a.listAccounts)
	mux.HandleFunc("POST /api/accounts/import", a.importAccounts)
	mux.HandleFunc("POST /api/accounts/delete", a.deleteAccounts)
	mux.HandleFunc("POST /api/accounts/export", a.exportAccounts)
	mux.HandleFunc("POST /api/fetch", a.batchFetch)
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
}

func (a *App) listAccounts(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"accounts": a.store.List()})
}

type importRequest struct {
	Content   string `json:"content"`
	Delimiter string `json:"delimiter"`
}

type rejectedLine struct {
	Line   int    `json:"line"`
	Reason string `json:"reason"`
}

func (a *App) importAccounts(w http.ResponseWriter, r *http.Request) {
	var req importRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return
	}
	if req.Delimiter == "" {
		req.Delimiter = "----"
	}
	if len(req.Delimiter) > 32 {
		writeError(w, http.StatusBadRequest, "分隔符过长")
		return
	}
	lines := strings.Split(strings.ReplaceAll(req.Content, "\r\n", "\n"), "\n")
	if len(lines) > 10000 {
		writeError(w, http.StatusBadRequest, "单次最多导入 10000 个邮箱")
		return
	}
	accounts := make([]Account, 0, len(lines))
	rejected := make([]rejectedLine, 0)
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Split(line, req.Delimiter)
		if len(fields) < 4 {
			rejected = append(rejected, rejectedLine{i + 1, "字段不足，应为：邮箱、密码、client_id、refresh_token"})
			continue
		}
		email := strings.TrimSpace(fields[0])
		password := strings.TrimSpace(fields[1])
		clientID := strings.TrimSpace(fields[2])
		refreshToken := strings.TrimSpace(strings.Join(fields[3:], req.Delimiter))
		address, err := mail.ParseAddress(email)
		if err != nil || !strings.EqualFold(address.Address, email) {
			rejected = append(rejected, rejectedLine{i + 1, "邮箱格式不正确"})
			continue
		}
		if clientID == "" || refreshToken == "" {
			rejected = append(rejected, rejectedLine{i + 1, "client_id 或 refresh_token 为空"})
			continue
		}
		accounts = append(accounts, Account{Email: email, Password: password, ClientID: clientID, RefreshToken: refreshToken})
	}
	if len(accounts) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "没有可导入的有效邮箱", "rejected": rejected})
		return
	}
	added, updated, err := a.store.UpsertMany(accounts)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "保存邮箱失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"added": added, "updated": updated, "rejected": rejected, "total": len(a.store.List())})
}

type idsRequest struct {
	IDs       []string `json:"ids"`
	Delimiter string   `json:"delimiter"`
}

func (a *App) deleteAccounts(w http.ResponseWriter, r *http.Request) {
	var req idsRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return
	}
	if len(req.IDs) == 0 {
		writeError(w, http.StatusBadRequest, "请选择邮箱")
		return
	}
	deleted, err := a.store.Delete(req.IDs)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "删除失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted})
}

func (a *App) exportAccounts(w http.ResponseWriter, r *http.Request) {
	var req idsRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return
	}
	if req.Delimiter == "" {
		req.Delimiter = "----"
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="appleemail-accounts.txt"`)
	_, _ = io.WriteString(w, a.store.Export(req.IDs, req.Delimiter))
}

type fetchRequest struct {
	IDs         []string `json:"ids"`
	Mailbox     string   `json:"mailbox"`
	Mode        string   `json:"mode"`
	Concurrency int      `json:"concurrency"`
	APIPassword string   `json:"api_password"`
}

type fetchResult struct {
	ID         string          `json:"id"`
	Email      string          `json:"email"`
	OK         bool            `json:"ok"`
	Status     int             `json:"status"`
	Data       json.RawMessage `json:"data,omitempty"`
	Error      string          `json:"error,omitempty"`
	DurationMS int64           `json:"duration_ms"`
}

func (a *App) batchFetch(w http.ResponseWriter, r *http.Request) {
	var req fetchRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return
	}
	if len(req.IDs) == 0 || len(req.IDs) > 10000 {
		writeError(w, http.StatusBadRequest, "请选择 1 到 10000 个邮箱")
		return
	}
	if req.Mailbox != "INBOX" && req.Mailbox != "Junk" {
		writeError(w, http.StatusBadRequest, "mailbox 只能是 INBOX 或 Junk")
		return
	}
	if req.Mode != "all" && req.Mode != "new" {
		writeError(w, http.StatusBadRequest, "mode 只能是 all 或 new")
		return
	}
	if req.Concurrency < 1 {
		req.Concurrency = 5
	}
	if req.Concurrency > 20 {
		req.Concurrency = 20
	}
	password := req.APIPassword
	if password == "" {
		password = a.config.APIPassword
	}

	type job struct {
		index   int
		account Account
	}
	jobs := make(chan job)
	results := make([]fetchResult, len(req.IDs))
	var wg sync.WaitGroup
	for range req.Concurrency {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for item := range jobs {
				results[item.index] = a.fetchOne(r.Context(), item.account, req.Mailbox, req.Mode, password)
			}
		}()
	}
	for i, id := range req.IDs {
		account, ok := a.store.Get(id)
		if !ok {
			results[i] = fetchResult{ID: id, Error: "邮箱不存在"}
			continue
		}
		jobs <- job{i, account}
	}
	close(jobs)
	wg.Wait()
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}

func (a *App) fetchOne(ctx context.Context, account Account, mailbox, mode, password string) fetchResult {
	started := time.Now()
	result := fetchResult{ID: account.ID, Email: account.Email}
	payload := map[string]string{
		"refresh_token": account.RefreshToken,
		"client_id":     account.ClientID,
		"email":         account.Email,
		"mailbox":       mailbox,
		"response_type": "json",
	}
	if password != "" {
		payload["password"] = password
	}
	body, _ := json.Marshal(payload)
	endpoint := a.config.BaseURL + "/api/mail-" + mode

	var responseBody []byte
	var status int
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			lastErr = err
			break
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Accept", "application/json")
		response, err := a.config.HTTPClient.Do(request)
		if err != nil {
			lastErr = err
		} else {
			status = response.StatusCode
			responseBody, err = io.ReadAll(io.LimitReader(response.Body, maxRequestBody))
			response.Body.Close()
			if err != nil {
				lastErr = err
			} else if status < 500 && status != http.StatusTooManyRequests {
				lastErr = nil
				break
			} else {
				lastErr = fmt.Errorf("上游状态码 %d", status)
			}
		}
		if attempt < 2 {
			select {
			case <-ctx.Done():
				lastErr = ctx.Err()
				attempt = 3
			case <-time.After(time.Duration(attempt+1) * 500 * time.Millisecond):
			}
		}
	}
	result.Status = status
	result.DurationMS = time.Since(started).Milliseconds()
	if lastErr != nil && len(responseBody) == 0 {
		result.Error = lastErr.Error()
		return result
	}
	if !json.Valid(responseBody) {
		result.Error = "上游返回了非 JSON 数据"
		return result
	}
	result.Data = responseBody
	result.OK = status >= 200 && status < 300
	if !result.OK {
		result.Error = upstreamError(responseBody, status)
	}
	var envelope struct {
		NewRefreshToken string `json:"new_refresh_token"`
	}
	if json.Unmarshal(responseBody, &envelope) == nil && envelope.NewRefreshToken != "" {
		_ = a.store.UpdateRefreshToken(account.ID, envelope.NewRefreshToken)
	}
	return result
}

func upstreamError(body []byte, status int) string {
	var value map[string]any
	if json.Unmarshal(body, &value) == nil {
		for _, key := range []string{"error", "message", "msg"} {
			if text, ok := value[key].(string); ok && text != "" {
				return text
			}
		}
	}
	return "上游请求失败（HTTP " + strconv.Itoa(status) + "）"
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBody)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) {
			writeError(w, http.StatusBadRequest, "JSON 格式错误")
		} else {
			writeError(w, http.StatusBadRequest, "请求参数错误: "+err.Error())
		}
		return err
	}
	return nil
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
