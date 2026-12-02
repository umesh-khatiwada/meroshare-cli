// Package fakeapi is an in-process fake of the MeroShare backend for tests.
// All data is fictional.
package fakeapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// Token is the session token the fake issues and accepts.
const Token = "fake-token"

// Server is a fake MeroShare backend. Mutate its fields before making calls.
type Server struct {
	*httptest.Server

	Mu           sync.Mutex
	Issues       []map[string]any
	Detail       map[string]any
	Banks        []map[string]any
	Accounts     []map[string]any
	Applications []map[string]any

	// Apply behaviour.
	ApplyStatus     int           // default 201
	ApplyReply      string        // default success JSON
	ApplyDelay      time.Duration // sleep before replying (simulate timeout)
	RecordOnApply   bool          // add the issue to Applications when applied
	ApplyCalls      int
	LastApplyRaw    []byte
	OtherCalls      []string
	PortfolioCalled bool
}

// BaseURL returns the base URL to give meroshare.New.
func (s *Server) BaseURL() string { return s.URL + "/api/meroShare/" }

// New starts a fake with one open issue (EXAMPLE, share id 803), one bank
// with one account, and an empty application history.
func New(t testing.TB) *Server {
	t.Helper()
	now := time.Now().UTC()
	s := &Server{
		Issues: []map[string]any{{
			"companyShareId": 803, "scrip": "EXAMPLE", "companyName": "Example Hydro Ltd",
			"shareTypeName": "IPO", "shareGroupName": "Ordinary Shares", "subGroup": "For General Public",
			"issueOpenDate": "Jan 1, 2026 9:00:00 AM", "issueCloseDate": "Jan 9, 2026 5:00:00 PM",
			"statusName": "CREATE_APPROVE",
		}},
		Detail: map[string]any{
			"companyShareId": 803, "scrip": "EXAMPLE", "companyName": "Example Hydro Ltd", "shareTypeName": "IPO",
			"minUnit": 10, "maxUnit": 1000, "multipleOf": 10, "sharePerUnit": 100.0,
			"minIssueOpenDate":     now.Add(-24 * time.Hour).Format(time.RFC3339),
			"maxIssueCloseDate":    now.Add(24 * time.Hour).Format(time.RFC3339),
			"maxIssueCloseDateStr": "2026-01-09 05:00 PM",
		},
		Banks: []map[string]any{{"id": 44, "code": "2301", "name": "TEST BANK LTD."}},
		Accounts: []map[string]any{{
			"id": 900, "accountNumber": "00100000001234", "accountBranchId": 5, "accountTypeId": 1,
			"accountTypeName": "SAVING ACCOUNT", "branchName": "MAIN",
		}},
		Applications: []map[string]any{},
		ApplyStatus:  http.StatusCreated,
		ApplyReply:   `{"message":"Share has been applied successfully.","status":"CREATED"}`,
	}
	s.Server = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.Close)
	return s
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/meroShare")
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }

	if path != "/capital/" && path != "/auth/" && r.Header.Get("Authorization") != Token {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if path != "/applicantForm/share/apply" {
		s.OtherCalls = append(s.OtherCalls, r.Method+" "+path)
	}

	switch {
	case path == "/capital/":
		write([]map[string]any{{"code": "13700", "id": 174, "name": "TEST CAPITAL LIMITED"}})
	case path == "/auth/":
		w.Header().Set("Authorization", Token)
		write(map[string]any{"message": "ok"})
	case path == "/ownDetail/":
		write(map[string]any{"name": "Test User", "demat": "1301000000000000", "boid": "00000000", "clientCode": "13700"})
	case path == "/companyShare/applicableIssue/":
		write(map[string]any{"object": s.Issues, "totalCount": len(s.Issues)})
	case strings.HasPrefix(path, "/active/"):
		write(s.Detail)
	case path == "/bank/":
		write(s.Banks)
	case strings.HasPrefix(path, "/bank/"):
		write(s.Accounts)
	case path == "/applicantForm/active/search/":
		write(map[string]any{"object": s.Applications, "totalCount": len(s.Applications)})
	case strings.HasPrefix(path, "/applicantForm/report/detail/"):
		write(map[string]any{"statusName": "Alloted", "stageName": "SHARED_RESULT_UPLOADED", "meroshareRemark": "Allotted", "appliedKitta": 10, "receivedKitta": 10, "amount": 1000.0})
	case r.URL.Path == "/api/meroShareView/myPortfolio/":
		s.PortfolioCalled = true
		write(map[string]any{
			"meroShareMyPortfolio":       []map[string]any{{"script": "EXAMPLE", "scriptDesc": "EXAMPLE HYDRO", "currentBalance": 10.0, "lastTransactionPrice": "200", "previousClosingPrice": "190", "valueOfLastTransPrice": 2000.0, "valueOfPrevClosingPrice": 1900.0}},
			"totalItems":                 1,
			"totalValueOfLastTransPrice": 2000.0, "totalValueOfPrevClosingPrice": 1900.0,
		})
	case path == "/applicantForm/share/apply":
		s.ApplyCalls++
		s.LastApplyRaw, _ = io.ReadAll(r.Body)
		if s.RecordOnApply {
			s.Applications = append(s.Applications, map[string]any{"applicantFormId": 1, "companyShareId": 803, "scrip": "EXAMPLE", "statusName": "TRANSACTION_SUCCESS"})
		}
		delay := s.ApplyDelay
		s.Mu.Unlock()
		time.Sleep(delay)
		s.Mu.Lock()
		w.WriteHeader(s.ApplyStatus)
		_, _ = io.WriteString(w, s.ApplyReply)
	default:
		http.NotFound(w, r)
	}
}
