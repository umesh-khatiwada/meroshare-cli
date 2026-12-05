package meroshare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// FlexInt decodes a JSON number or a numeric string (the backend is not
// consistent about which it sends for ids and kitta). Empty or null is 0.
type FlexInt int

// UnmarshalJSON implements json.Unmarshaler.
func (f *FlexInt) UnmarshalJSON(b []byte) error {
	s := strings.Trim(strings.TrimSpace(string(b)), `"`)
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	n, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return fmt.Errorf("not a number: %s", b)
	}
	*f = FlexInt(int(n))
	return nil
}

// ReapplyForm is the user's existing application for an issue, as returned by
// applicantForm/reapply/{companyShareId}. The web app loads it before both
// re-applying after a rejection and editing a pending application.
type ReapplyForm struct {
	ID                FlexInt `json:"id"`
	ApplicantFormID   FlexInt `json:"applicantFormId"`
	CompanyShareID    FlexInt `json:"companyShareId"`
	Demat             string  `json:"demat"`
	BOID              string  `json:"boid"`
	AccountNumber     string  `json:"accountNumber"`
	CustomerID        FlexInt `json:"customerId"`
	AccountBranchID   FlexInt `json:"accountBranchId"`
	AccountBranchName string  `json:"accountBranchName"`
	AccountTypeID     FlexInt `json:"accountTypeId"`
	BankID            FlexInt `json:"bankId"`
	AppliedKitta      FlexInt `json:"appliedKitta"`
	SharePerUnit      float64 `json:"sharePerUnit"`
	Status            string  `json:"statusName"`
	ShareCriteriaID   FlexInt `json:"shareCriteriaId"`
}

// EditRequest is the body of an application edit. It is the apply body plus
// the existing form's id, mirroring the web app's getEditModel.
type EditRequest struct {
	ApplyRequest
	ID int `json:"id,omitempty"`
}

// MigratedApplication is one entry in the pre-migration (old) application
// history.
type MigratedApplication struct {
	ApplicantFormID int    `json:"applicantFormId"`
	CompanyShareID  int    `json:"companyShareId"`
	Scrip           string `json:"scrip"`
	CompanyName     string `json:"companyName"`
	ShareType       string `json:"shareTypeName"`
	ShareGroup      string `json:"shareGroupName,omitempty"`
	SubGroup        string `json:"subGroup"`
	Status          string `json:"statusName,omitempty"`
}

// HintSessionError adds a login hint to an HTTP 500 from an authenticated read
// call: MeroShare answers an expired session that way instead of with 401.
func HintSessionError(err error) error {
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusInternalServerError {
		return fmt.Errorf("%w; this is usually an expired session, log in again", err)
	}
	return err
}

// ReapplyForm fetches the existing application for an issue. The id is the
// company share id, not the applicant form id.
func (c *Client) ReapplyForm(ctx context.Context, companyShareID int) (*ReapplyForm, error) {
	var out ReapplyForm
	if _, err := c.do(ctx, http.MethodGet, "applicantForm/reapply/"+strconv.Itoa(companyShareID), nil, &out, true); err != nil {
		return nil, fmt.Errorf("load existing application: %w", HintSessionError(err))
	}
	return &out, nil
}

// Reapply re-submits a rejected application. This blocks real money in the
// bank account. The body is the same as Apply; the path carries the applicant
// form id. Live-verified: HTTP 201 "Share has been applied successfully".
func (c *Client) Reapply(ctx context.Context, applicantFormID int, r ApplyRequest) (*ApplyResult, error) {
	var out ApplyResult
	if _, err := c.do(ctx, http.MethodPost, "applicantForm/share/reapply/"+strconv.Itoa(applicantFormID), r, &out, true); err != nil {
		return nil, fmt.Errorf("reapply: %w", err)
	}
	return &out, nil
}

// EditApplication changes a pending application (e.g. kitta or CRN) before
// the issue closes. This changes the amount blocked in the bank account.
//
// The request shape follows the MeroShare web app's applicantForm/share/edit
// call; it has been verified against fakes only, not the live backend.
func (c *Client) EditApplication(ctx context.Context, applicantFormID int, r EditRequest) (*ApplyResult, error) {
	var out ApplyResult
	if _, err := c.do(ctx, http.MethodPost, "applicantForm/share/edit/"+strconv.Itoa(applicantFormID), r, &out, true); err != nil {
		return nil, fmt.Errorf("edit application: %w", err)
	}
	return &out, nil
}

// MigratedApplications lists applications made before MeroShare's data
// migration (the web app's "old application report").
func (c *Client) MigratedApplications(ctx context.Context) ([]MigratedApplication, error) {
	body := map[string]any{
		"filterFieldParams": []map[string]string{
			{"key": "companyShare.companyIssue.companyISIN.script", "alias": "Scrip"},
			{"key": "companyShare.companyIssue.companyISIN.company.name", "alias": "Company Name"},
		},
		"page": 1, "size": 200,
		"searchRoleViewConstants": "VIEW",
		"filterDateParams": []map[string]string{
			{"key": "appliedDate", "condition": "", "alias": "", "value": ""},
			{"key": "appliedDate", "condition": "", "alias": "", "value": ""},
		},
	}
	var out searchResponse[MigratedApplication]
	if _, err := c.do(ctx, http.MethodPost, "migrated/applicantForm/search/", body, &out, true); err != nil {
		return nil, fmt.Errorf("list old applications: %w", HintSessionError(err))
	}
	return nonNil(out.Object), nil
}

// MigratedApplicationDetail returns the report for one old application.
func (c *Client) MigratedApplicationDetail(ctx context.Context, applicantFormID int) (*ApplicationDetail, error) {
	var out ApplicationDetail
	if _, err := c.do(ctx, http.MethodGet, "migrated/applicantForm/report/"+strconv.Itoa(applicantFormID), nil, &out, true); err != nil {
		return nil, fmt.Errorf("old application detail: %w", HintSessionError(err))
	}
	return &out, nil
}

// CurrentIssues lists all currently open issues, including ones the user
// cannot apply for (the web app's "current issue" tab).
func (c *Client) CurrentIssues(ctx context.Context) ([]Issue, error) {
	body := map[string]any{
		"filterFieldParams": []map[string]string{
			{"key": "companyIssue.companyISIN.script", "alias": "Scrip"},
			{"key": "companyIssue.companyISIN.company.name", "alias": "Company Name"},
			{"key": "companyIssue.assignedToClient.name", "value": "", "alias": "Issue Manager"},
		},
		"page": 1, "size": 200,
		"searchRoleViewConstants": "VIEW_OPEN_SHARE",
		"filterDateParams": []map[string]string{
			{"key": "minIssueOpenDate", "condition": "", "alias": "", "value": ""},
			{"key": "maxIssueCloseDate", "condition": "", "alias": "", "value": ""},
		},
	}
	var out searchResponse[Issue]
	if _, err := c.do(ctx, http.MethodPost, "companyShare/currentIssue", body, &out, true); err != nil {
		return nil, fmt.Errorf("list current issues: %w", HintSessionError(err))
	}
	return nonNil(out.Object), nil
}

// ApplicationReportPDF downloads the PDF report of one application.
func (c *Client) ApplicationReportPDF(ctx context.Context, applicantFormID int) ([]byte, error) {
	return c.pdf(ctx, "applicantForm/report/pdf/"+strconv.Itoa(applicantFormID), "application report")
}

// MigratedApplicationReportPDF downloads the PDF report of one old application.
func (c *Client) MigratedApplicationReportPDF(ctx context.Context, applicantFormID int) ([]byte, error) {
	return c.pdf(ctx, "migrated/applicantForm/report/pdf/"+strconv.Itoa(applicantFormID), "old application report")
}

// Prospectus downloads the prospectus of an issue.
func (c *Client) Prospectus(ctx context.Context, companyShareID int) ([]byte, error) {
	return c.pdf(ctx, "prospectus/"+strconv.Itoa(companyShareID), "prospectus")
}

// pdf downloads a file and rejects empty or JSON (error) bodies.
func (c *Client) pdf(ctx context.Context, path, what string) ([]byte, error) {
	b, _, err := c.doBytes(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", what, HintSessionError(err))
	}
	t := bytes.TrimSpace(b)
	if len(t) == 0 {
		return nil, fmt.Errorf("download %s: server returned an empty file", what)
	}
	if t[0] == '{' {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(t, &e)
		if e.Message == "" {
			e.Message = "server returned JSON instead of a file"
		}
		return nil, fmt.Errorf("download %s: %s", what, e.Message)
	}
	return b, nil
}
