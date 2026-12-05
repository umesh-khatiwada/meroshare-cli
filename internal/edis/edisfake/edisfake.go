// Package edisfake is an in-memory fake of the MeroShare EDIS and
// bank-request endpoints for tests. All data is fake.
package edisfake

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// Token is the session token the fake accepts.
const Token = "fake-token"

// AccountNumber is the fake bank account number used in bank requests.
const AccountNumber = "00100000009876"

// Server is a fake backend. Exported fields may be changed between requests;
// read the recorded fields after the requests are done.
type Server struct {
	*httptest.Server

	mu sync.Mutex
	// WACCBlocked makes EDIS/check/ refuse with a reason.
	WACCBlocked bool
	// TransferStatus is the HTTP status of EDIS/transfer/ (default 200).
	TransferStatus int
	// Pending maps settlement id -> settlement date of pending settlements.
	Pending map[string]string
	// Contracts maps settlement id -> its contract objects.
	Contracts map[string][]map[string]any

	TransferCalls    int
	CheckBodies      [][]byte
	TransferBodies   [][]byte
	ReportBodies     [][]byte
	ReportPaths      []string
	NodelBodies      [][]byte
	BankChangeBodies [][]byte
}

// New starts a fake with one pending settlement ("1201000000000001") of two
// EXAMPLE sell trades.
func New(t testing.TB) *Server {
	t.Helper()
	s := &Server{
		TransferStatus: http.StatusOK,
		Pending:        map[string]string{"1201000000000001": "2026-12-03"},
		Contracts: map[string][]map[string]any{
			"1201000000000001": {
				contract(11, "C-1", 10, 500.5),
				contract(12, "C-2", 5, 501),
			},
		},
	}
	s.Server = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.Close)
	return s
}

func contract(id int, no string, qty int, rate float64) map[string]any {
	return map[string]any{
		"id": id, "contractNumber": no, "quantity": qty, "transferQuantity": qty, "rate": rate,
		"extraServerField": "keep-me",
		"obligation": map[string]any{
			"settleId": "1201000000000001", "settleDate": "2026-12-03", "tradeDate": "2026-12-01",
			"scriptCode": "EXAMPLE", "isin": "NPE000A00000", "poolAccount": "1301000000099999",
			"sellClient": "TEST01", "sellCmId": 99, "wacc": 400.25,
		},
	}
}

// BaseURL is the API base for meroshare.New.
func (s *Server) BaseURL() string { return s.URL + "/api/meroShare/" }

// Set changes fake state under the lock.
func (s *Server) Set(f func(*Server)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(s)
}

// Get reads fake state under the lock.
func (s *Server) Get(f func(*Server)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(s)
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	fail := func(code int, msg string) {
		w.WriteHeader(code)
		write(map[string]any{"message": msg, "errorCode": code})
	}
	if r.Header.Get("Authorization") != Token {
		fail(http.StatusUnauthorized, "Unauthorized")
		return
	}
	body, _ := io.ReadAll(r.Body)
	p := r.URL.Path
	switch {
	case r.Method == http.MethodGet && p == "/api/meroShare/ownDetail/":
		write(map[string]any{"name": "TEST USER", "demat": "1301010000000001", "boid": "00000001", "clientCode": "10100"})

	case r.Method == http.MethodGet && p == "/api/EDIS/check/":
		if s.WACCBlocked {
			fail(http.StatusBadRequest, "Please update WACC for EXAMPLE in My Purchase Source")
			return
		}
		w.WriteHeader(http.StatusOK)
	case r.Method == http.MethodGet && p == "/api/EDIS/accountType/check/":
		write(false)
	case r.Method == http.MethodGet && p == "/api/EDIS/disclaimer/":
		write(map[string]any{"fieldValue": "Test disclaimer."})
	case r.Method == http.MethodGet && p == "/api/EDIS/statusName/":
		write([]map[string]any{{"id": 1, "name": "APPROVED", "description": "Approved"}})
	case r.Method == http.MethodPost && p == "/api/EDIS/transfer/active/":
		var in map[string]string
		if json.Unmarshal(body, &in) != nil || in["demat"] != "1301010000000001" {
			fail(http.StatusBadRequest, "bad demat")
			return
		}
		out := []map[string]any{}
		for id, d := range s.Pending {
			out = append(out, map[string]any{"settlementId": id, "settlementDate": d})
		}
		write(out)
	case r.Method == http.MethodGet && strings.HasPrefix(p, "/api/EDIS/transfer/detail/"):
		id := strings.TrimPrefix(p, "/api/EDIS/transfer/detail/")
		write(nonNil(s.Contracts[id]))
	case r.Method == http.MethodPost && p == "/api/EDIS/transfer/check/":
		s.CheckBodies = append(s.CheckBodies, body)
		var in []map[string]any
		if json.Unmarshal(body, &in) != nil || len(in) == 0 {
			fail(http.StatusBadRequest, "Please select atleast one settlement")
			return
		}
		for _, m := range in {
			if m["isEdit"] != true {
				fail(http.StatusBadRequest, "contract not selected")
				return
			}
			m["ltQty"], m["stQty"], m["mergerQty"] = m["transferQuantity"], 0, 0
		}
		write(in)
	case r.Method == http.MethodPost && p == "/api/EDIS/transfer/":
		s.TransferCalls++
		s.TransferBodies = append(s.TransferBodies, body)
		if s.TransferStatus != http.StatusOK {
			fail(s.TransferStatus, "transfer failed")
			return
		}
		var in []map[string]any
		_ = json.Unmarshal(body, &in)
		for _, m := range in {
			if ob, ok := m["obligation"].(map[string]any); ok {
				id, _ := ob["settleId"].(string)
				delete(s.Pending, id)
			}
		}
		write(map[string]any{"message": "Transfer request placed successfully."})
	case r.Method == http.MethodPost && (p == "/api/EDIS/report/search/" || p == "/api/EDIS/migrated/report/search/"):
		s.ReportBodies = append(s.ReportBodies, body)
		s.ReportPaths = append(s.ReportPaths, p)
		write(map[string]any{"totalCount": 1, "object": []map[string]any{{
			"contract": map[string]any{"contractNumber": "C-1", "obligation": map[string]any{"settleId": "1201000000000001", "scriptCode": "EXAMPLE"}},
			"quantity": 10, "ltQty": 10, "stQty": 0, "mergerQty": 0, "wacc": 400.25, "requestedDate": "2026-12-02",
			"requestStatus":            map[string]any{"name": "APPROVED"},
			"eDISTransactionStatusDto": map[string]any{"description": "Settled"},
		}}})
	case r.Method == http.MethodPost && p == "/api/EDIS/nodel/":
		s.NodelBodies = append(s.NodelBodies, body)
		write(map[string]any{"totalCount": 1, "object": []map[string]any{{
			"clientBoid": "1301010000000001", "contractNo": "C-9", "scriptCode": "EXAMPLE", "quantity": 3,
			"sellCmId": 99, "tradeDate": "2026-11-30", "nodelStartDate": "2026-11-30", "nodelEndDate": "2026-12-02",
		}}})

	case r.Method == http.MethodGet && p == "/api/bankRequest/":
		write([]map[string]any{{
			"boid": "1301010000000001", "name": "TEST USER", "accountNumber": AccountNumber, "createdDate": "2026-11-01",
			"bank": map[string]any{"name": "TEST BANK"}, "branch": map[string]any{"name": "MAIN"},
			"accountType": map[string]any{"name": "SAVING"}, "status": map[string]any{"name": "PENDING"},
		}})
	case r.Method == http.MethodGet && p == "/api/bankRequest/bank/":
		write([]map[string]any{{"id": 7, "code": "0042 ", "name": "TEST BANK"}, {"id": 8, "code": "0043", "name": "OTHER BANK"}})
	case r.Method == http.MethodGet && p == "/api/bankRequest/branch/0042":
		write([]map[string]any{{"id": 70, "code": "001", "name": "MAIN"}, {"id": 71, "code": "002", "name": "SECOND"}})
	case r.Method == http.MethodGet && p == "/api/bankRequest/accountType/":
		write([]map[string]any{{"id": 1, "name": "SAVING"}, {"id": 2, "name": "CURRENT"}})
	case r.Method == http.MethodPost && p == "/api/bankRequest/":
		s.BankChangeBodies = append(s.BankChangeBodies, body)
		write(map[string]any{"message": "Bank request for account " + AccountNumber + " submitted."})
	default:
		fail(http.StatusNotFound, "no route "+r.Method+" "+p)
	}
}

func nonNil(v []map[string]any) []map[string]any {
	if v == nil {
		return []map[string]any{}
	}
	return v
}
