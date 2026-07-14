package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type Account struct {
	ID           string    `json:"id"`
	Email        string    `json:"email"`
	Password     string    `json:"password"`
	ClientID     string    `json:"client_id"`
	RefreshToken string    `json:"refresh_token"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type AccountView struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (a Account) View() AccountView {
	return AccountView{ID: a.ID, Email: a.Email, CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt}
}

type Store struct {
	mu       sync.RWMutex
	filePath string
	accounts map[string]Account
}

func NewStore(filePath string) (*Store, error) {
	s := &Store{filePath: filePath, accounts: make(map[string]Account)}
	data, err := os.ReadFile(filePath)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var accounts []Account
	if err := json.Unmarshal(data, &accounts); err != nil {
		return nil, fmt.Errorf("解析 %s: %w", filePath, err)
	}
	for _, account := range accounts {
		s.accounts[account.ID] = account
	}
	return s, nil
}

func (s *Store) List() []AccountView {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]AccountView, 0, len(s.accounts))
	for _, account := range s.accounts {
		result = append(result, account.View())
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Email < result[j].Email })
	return result
}

func (s *Store) Get(id string) (Account, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	account, ok := s.accounts[id]
	return account, ok
}

func (s *Store) UpsertMany(incoming []Account) (added, updated int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	byEmail := make(map[string]string, len(s.accounts))
	for id, account := range s.accounts {
		byEmail[strings.ToLower(account.Email)] = id
	}
	for _, account := range incoming {
		key := strings.ToLower(account.Email)
		if id, ok := byEmail[key]; ok {
			old := s.accounts[id]
			account.ID = id
			account.CreatedAt = old.CreatedAt
			account.UpdatedAt = now
			s.accounts[id] = account
			updated++
			continue
		}
		account.ID = newID()
		account.CreatedAt = now
		account.UpdatedAt = now
		s.accounts[account.ID] = account
		byEmail[key] = account.ID
		added++
	}
	if err := s.saveLocked(); err != nil {
		return 0, 0, err
	}
	return added, updated, nil
}

func (s *Store) UpdateRefreshToken(id, token string) error {
	if token == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	account, ok := s.accounts[id]
	if !ok {
		return os.ErrNotExist
	}
	if account.RefreshToken == token {
		return nil
	}
	account.RefreshToken = token
	account.UpdatedAt = time.Now()
	s.accounts[id] = account
	return s.saveLocked()
}

func (s *Store) Delete(ids []string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	deleted := 0
	for _, id := range ids {
		if _, ok := s.accounts[id]; ok {
			delete(s.accounts, id)
			deleted++
		}
	}
	if deleted > 0 {
		if err := s.saveLocked(); err != nil {
			return 0, err
		}
	}
	return deleted, nil
}

func (s *Store) Export(ids []string, delimiter string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	selected := make(map[string]bool, len(ids))
	for _, id := range ids {
		selected[id] = true
	}
	accounts := make([]Account, 0, len(s.accounts))
	for _, account := range s.accounts {
		if len(selected) == 0 || selected[account.ID] {
			accounts = append(accounts, account)
		}
	}
	sort.Slice(accounts, func(i, j int) bool { return accounts[i].Email < accounts[j].Email })
	var b strings.Builder
	for _, account := range accounts {
		fmt.Fprintf(&b, "%s%s%s%s%s%s%s\n", account.Email, delimiter, account.Password, delimiter, account.ClientID, delimiter, account.RefreshToken)
	}
	return b.String()
}

func (s *Store) saveLocked() error {
	accounts := make([]Account, 0, len(s.accounts))
	for _, account := range s.accounts {
		accounts = append(accounts, account)
	}
	sort.Slice(accounts, func(i, j int) bool { return accounts[i].Email < accounts[j].Email })
	data, err := json.MarshalIndent(accounts, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.filePath), 0o700); err != nil {
		return err
	}
	temp := s.filePath + ".tmp"
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temp, s.filePath)
}

func newID() string {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}
