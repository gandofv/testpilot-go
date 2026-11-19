package platform

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Store performs copy-on-write updates. A failed callback or disk write never
// publishes a partially updated in-memory state.
type Store struct {
	mu   sync.RWMutex
	path string
	data Data
}

func NewStore(path, adminPassword string) (*Store, error) {
	s := &Store{path: path}
	if b, err := os.ReadFile(path); err == nil {
		if err = json.Unmarshal(b, &s.data); err != nil {
			return nil, fmt.Errorf("decode state: %w", err)
		}
		interrupted := false
		for i := range s.data.Executions {
			if s.data.Executions[i].Status == "running" {
				s.data.Executions[i].Status = "interrupted"
				ended := time.Now().UTC()
				s.data.Executions[i].FinishedAt = &ended
				interrupted = true
			}
		}
		if interrupted {
			for i := range s.data.Tasks {
				if s.data.Tasks[i].Status == "running" {
					s.data.Tasks[i].Status = "failed"
				}
			}
			if err := s.persist(s.data); err != nil {
				return nil, err
			}
		}
		return s, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if adminPassword == "" {
		return nil, errors.New("ADMIN_PASSWORD must be set on first launch")
	}
	salt, hash, err := HashPassword(adminPassword)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	s.data = Data{NextID: 100, Projects: []Project{{ID: 1, Name: "Commerce API", Code: "CMA-001", Description: "订单、账户与支付接口回归", Owner: "QA Team", Status: "active", CreatedAt: now.AddDate(0, 0, -26)}, {ID: 2, Name: "Live Streaming", Code: "LVS-002", Description: "直播互动与弹幕系统质量保障", Owner: "QA Team", Status: "active", CreatedAt: now.AddDate(0, 0, -18)}, {ID: 3, Name: "Mobile App", Code: "APP-003", Description: "移动端核心路径自动化验证", Owner: "Mobile Team", Status: "paused", CreatedAt: now.AddDate(0, 0, -8)}},
		Tasks:  []Task{{ID: 4, ProjectID: 1, Name: "订单服务回归", Description: "验证订单查询与错误状态", Status: "ready", Priority: "high", Environment: "local", CreatedAt: now.AddDate(0, 0, -5)}, {ID: 5, ProjectID: 2, Name: "直播接口冒烟", Description: "检查直播服务基础健康状态", Status: "ready", Priority: "medium", Environment: "local", CreatedAt: now.AddDate(0, 0, -3)}, {ID: 6, ProjectID: 3, Name: "移动端 API 检查", Description: "验证移动端接口健康", Status: "ready", Priority: "low", Environment: "local", CreatedAt: now.AddDate(0, 0, -1)}},
		Suites: []Suite{{ID: 7, ProjectID: 1, Name: "订单接口", Description: "订单 API 主要校验", CreatedAt: now}, {ID: 8, ProjectID: 2, Name: "直播接口", Description: "直播接口可用性校验", CreatedAt: now}, {ID: 9, ProjectID: 3, Name: "移动端基础", Description: "移动 API 健康检查", CreatedAt: now}},
		Cases:  []Case{{ID: 10, SuiteID: 7, Name: "健康接口返回 200", Priority: "P0", Type: "api", Method: "GET", URL: "http://localhost:8080/api/health", ExpectedStatus: 200, ExpectContains: "ok", CreatedAt: now}, {ID: 11, SuiteID: 7, Name: "不存在的接口返回 404", Priority: "P1", Type: "api", Method: "GET", URL: "http://localhost:8080/api/not-found", ExpectedStatus: 404, CreatedAt: now}, {ID: 12, SuiteID: 8, Name: "直播服务健康检查", Priority: "P0", Type: "api", Method: "GET", URL: "http://localhost:8080/api/health", ExpectedStatus: 200, CreatedAt: now}, {ID: 13, SuiteID: 9, Name: "客户端 API 健康检查", Priority: "P1", Type: "api", Method: "GET", URL: "http://localhost:8080/api/health", ExpectedStatus: 200, CreatedAt: now}},
		Steps:  []Step{{ID: 15, CaseID: 10, Order: 1, Description: "请求健康检查接口", Expected: "HTTP 200", CreatedAt: now}, {ID: 16, CaseID: 11, Order: 1, Description: "请求不存在的地址", Expected: "HTTP 404", CreatedAt: now}},
		Users:  []User{{ID: 14, Username: "admin", DisplayName: "Platform Admin", Role: "admin", Salt: salt, PasswordHash: hash, CreatedAt: now}}}
	if err = s.persist(s.data); err != nil {
		return nil, err
	}
	return s, nil
}
func (s *Store) Snapshot() Data { s.mu.RLock(); defer s.mu.RUnlock(); return cloneData(s.data) }
func cloneData(v Data) Data {
	b, _ := json.Marshal(v)
	var cp Data
	_ = json.Unmarshal(b, &cp)
	return cp
}
func (s *Store) Update(fn func(*Data) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := cloneData(s.data)
	if err := fn(&cp); err != nil {
		return err
	}
	if err := s.persist(cp); err != nil {
		return err
	}
	s.data = cp
	return nil
}
func (s *Store) persist(data Data) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(s.path), ".state-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err := f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(name, s.path)
}
func randomString(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// PBKDF2-HMAC-SHA256; explicit implementation avoids runtime dependencies.
func pbkdf2SHA256(password, salt []byte, iterations int) []byte {
	var block [4]byte
	block[3] = 1
	mac := hmac.New(sha256.New, password)
	mac.Write(salt)
	mac.Write(block[:])
	u := mac.Sum(nil)
	out := append([]byte(nil), u...)
	for i := 1; i < iterations; i++ {
		mac.Reset()
		mac.Write(u)
		u = mac.Sum(nil)
		for j := range out {
			out[j] ^= u[j]
		}
	}
	return out
}

const passwordIterations = 120000

func HashPassword(password string) (salt, hash string, err error) {
	if len(password) < 8 {
		return "", "", errors.New("password needs at least 8 characters")
	}
	salt, err = randomString(18)
	if err != nil {
		return
	}
	hash = base64.RawStdEncoding.EncodeToString(pbkdf2SHA256([]byte(password), []byte(salt), passwordIterations))
	return
}
func VerifyPassword(password string, u User) bool {
	raw, err := base64.RawStdEncoding.DecodeString(u.PasswordHash)
	if err != nil {
		return false
	}
	candidate := pbkdf2SHA256([]byte(password), []byte(u.Salt), passwordIterations)
	return hmac.Equal(candidate, raw)
}
