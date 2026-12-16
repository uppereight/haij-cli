package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"
)

// caseRequest is what a fake /api/v1/cases server saw of one request.
type caseRequest struct {
	Method     string
	Path       string
	RequestURI string
	Query      url.Values
	Body       []byte
	Key        string
	KeySent    bool
}

// caseServer answers every request with status and body, recording each
// request it saw.
func caseServer(t *testing.T, status int, body string) (*Client, *[]caseRequest) {
	t.Helper()
	var seen []caseRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_, sent := r.Header["Idempotency-Key"]
		seen = append(seen, caseRequest{
			Method: r.Method, Path: r.URL.Path, RequestURI: r.RequestURI, Query: r.URL.Query(),
			Body: b, Key: r.Header.Get("Idempotency-Key"), KeySent: sent,
		})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return New(Config{BaseURL: srv.URL, Token: "tok"}), &seen
}

// only returns the one request the server saw.
func only(t *testing.T, seen *[]caseRequest) caseRequest {
	t.Helper()
	if len(*seen) != 1 {
		t.Fatalf("requests = %d, want 1", len(*seen))
	}
	return (*seen)[0]
}

// wantJSON compares a request body with the JSON want, as values.
func wantJSON(t *testing.T, got []byte, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("body %q is not JSON: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("want %q is not JSON: %v", want, err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("body = %s\nwant %s", got, want)
	}
}

func noKey(t *testing.T, r caseRequest) {
	t.Helper()
	if r.KeySent {
		t.Errorf("%s %s sent Idempotency-Key %q, want none", r.Method, r.Path, r.Key)
	}
}

const caseJSON = `{
	"id":"cs1","number":42,"subject":"Printer on fire","status":"in_progress","priority":"high",
	"waiting_on":"team","waiting_since":"2026-12-01T09:00:00Z",
	"source":{"kind":"api","id":null,"path":null},
	"contact_id":"ct1","requester_email":"ada@example.com","requester_name":"Ada","locale":"sv",
	"assignee":{"membership_id":"m1","email":"bob@example.com"},
	"first_response_at":"2026-12-01T10:00:00Z","resolved_at":null,
	"created_at":"2026-12-01T09:00:00Z","updated_at":"2026-12-02T09:00:00Z"
}`

const caseNoAssigneeJSON = `{
	"id":"cs2","number":43,"subject":"Quiet","status":"new","priority":"normal",
	"waiting_on":"team","waiting_since":"2026-12-03T09:00:00Z",
	"source":{"kind":"chat","id":"ch1","path":"/chats/ch1"},
	"contact_id":null,"requester_email":null,"requester_name":null,"locale":null,
	"assignee":null,"first_response_at":null,"resolved_at":null,
	"created_at":"2026-12-03T09:00:00Z","updated_at":"2026-12-03T09:00:00Z"
}`

func TestListCases(t *testing.T) {
	c, seen := caseServer(t, 200, `{"data":[`+caseJSON+`,`+caseNoAssigneeJSON+`],"has_more":true,"next_cursor":"cs2"}`)
	page, err := c.ListCases(context.Background(), ListCasesOptions{
		CaseFilter: CaseFilter{
			Status: "in_progress", WaitingOn: "team", AssignedMembershipID: "m1",
			ContactID: "ct1", Source: "api",
		},
		Limit:  25,
		Cursor: "cs0",
	})
	if err != nil {
		t.Fatal(err)
	}
	r := only(t, seen)
	if r.Method != "GET" || r.Path != "/api/v1/cases" {
		t.Errorf("request = %s %s", r.Method, r.Path)
	}
	noKey(t, r)
	want := url.Values{
		"status": {"in_progress"}, "waiting_on": {"team"}, "assigned_membership_id": {"m1"},
		"contact_id": {"ct1"}, "source": {"api"}, "limit": {"25"}, "cursor": {"cs0"},
	}
	if !reflect.DeepEqual(r.Query, want) {
		t.Errorf("query = %v\nwant %v", r.Query, want)
	}
	if len(page.Data) != 2 || !page.HasMore || page.NextCursor != "cs2" {
		t.Fatalf("page = %+v", page)
	}
	if page.Data[0].ID != "cs1" || page.Data[1].ID != "cs2" {
		t.Errorf("ids = %s, %s", page.Data[0].ID, page.Data[1].ID)
	}

	// Empty filters send no key at all; a null next_cursor reads as "".
	c, seen = caseServer(t, 200, `{"data":[],"has_more":false,"next_cursor":null}`)
	page, err = c.ListCases(context.Background(), ListCasesOptions{})
	if err != nil {
		t.Fatal(err)
	}
	r = only(t, seen)
	if len(r.Query) != 0 || r.RequestURI != "/api/v1/cases" {
		t.Errorf("empty filters sent %q (query %v)", r.RequestURI, r.Query)
	}
	if len(page.Data) != 0 || page.HasMore || page.NextCursor != "" {
		t.Errorf("page = %+v", page)
	}
}

func strp(s string) *string { return &s }

func TestGetCase(t *testing.T) {
	c, seen := caseServer(t, 200, `{"data":`+caseJSON+`}`)
	got, err := c.GetCase(context.Background(), "cs1")
	if err != nil {
		t.Fatal(err)
	}
	r := only(t, seen)
	if r.Method != "GET" || r.Path != "/api/v1/cases/cs1" {
		t.Errorf("request = %s %s", r.Method, r.Path)
	}
	noKey(t, r)
	want := Case{
		ID: "cs1", Number: 42, Subject: "Printer on fire", Status: "in_progress", Priority: "high",
		WaitingOn: "team", WaitingSince: "2026-12-01T09:00:00Z",
		Source:    CaseSource{Kind: "api"},
		ContactID: strp("ct1"), RequesterEmail: strp("ada@example.com"), RequesterName: strp("Ada"), Locale: strp("sv"),
		Assignee:        &CaseAssignee{MembershipID: "m1", Email: "bob@example.com"},
		FirstResponseAt: strp("2026-12-01T10:00:00Z"),
		CreatedAt:       "2026-12-01T09:00:00Z", UpdatedAt: "2026-12-02T09:00:00Z",
	}
	if !reflect.DeepEqual(*got, want) {
		t.Errorf("case = %+v\nwant %+v", *got, want)
	}

	c, _ = caseServer(t, 200, `{"data":`+caseNoAssigneeJSON+`}`)
	got, err = c.GetCase(context.Background(), "cs2")
	if err != nil {
		t.Fatal(err)
	}
	want = Case{
		ID: "cs2", Number: 43, Subject: "Quiet", Status: "new", Priority: "normal",
		WaitingOn: "team", WaitingSince: "2026-12-03T09:00:00Z",
		Source:    CaseSource{Kind: "chat", ID: strp("ch1"), Path: strp("/chats/ch1")},
		CreatedAt: "2026-12-03T09:00:00Z", UpdatedAt: "2026-12-03T09:00:00Z",
	}
	if !reflect.DeepEqual(*got, want) {
		t.Errorf("case = %+v\nwant %+v", *got, want)
	}
}

func TestCreateCase(t *testing.T) {
	c, seen := caseServer(t, 201, `{"data":`+caseJSON+`}`)
	got, err := c.CreateCase(context.Background(), CaseCreateInput{
		Subject: "Printer on fire", Body: "Smoke", Priority: "high",
		RequesterEmail: "ada@example.com", RequesterName: "Ada",
	}, "key-1")
	if err != nil {
		t.Fatal(err)
	}
	r := only(t, seen)
	if r.Method != "POST" || r.Path != "/api/v1/cases" {
		t.Errorf("request = %s %s", r.Method, r.Path)
	}
	if r.Key != "key-1" {
		t.Errorf("Idempotency-Key = %q, want key-1", r.Key)
	}
	wantJSON(t, r.Body, `{"case":{"subject":"Printer on fire","body":"Smoke","priority":"high",
		"requester_email":"ada@example.com","requester_name":"Ada"}}`)
	if got.ID != "cs1" || got.Number != 42 {
		t.Errorf("case = %+v", got)
	}

	// Only the subject: every optional field is left out.
	c, seen = caseServer(t, 201, `{"data":`+caseJSON+`}`)
	if _, err := c.CreateCase(context.Background(), CaseCreateInput{Subject: "Bare"}, "key-2"); err != nil {
		t.Fatal(err)
	}
	wantJSON(t, only(t, seen).Body, `{"case":{"subject":"Bare"}}`)
}

func TestUpdateCase(t *testing.T) {
	c, seen := caseServer(t, 200, `{"data":`+caseJSON+`}`)
	got, err := c.UpdateCase(context.Background(), "cs1", CaseUpdateInput{Status: strp("not_now")})
	if err != nil {
		t.Fatal(err)
	}
	r := only(t, seen)
	if r.Method != "PATCH" || r.Path != "/api/v1/cases/cs1" {
		t.Errorf("request = %s %s", r.Method, r.Path)
	}
	noKey(t, r)
	wantJSON(t, r.Body, `{"case":{"status":"not_now"}}`)
	if got.ID != "cs1" {
		t.Errorf("case = %+v", got)
	}

	c, seen = caseServer(t, 200, `{"data":`+caseJSON+`}`)
	if _, err := c.UpdateCase(context.Background(), "cs1", CaseUpdateInput{Subject: strp("New"), Priority: strp("low")}); err != nil {
		t.Fatal(err)
	}
	wantJSON(t, only(t, seen).Body, `{"case":{"subject":"New","priority":"low"}}`)
}

func TestAssignAndUnassignCase(t *testing.T) {
	c, seen := caseServer(t, 200, `{"data":`+caseJSON+`}`)
	got, err := c.AssignCase(context.Background(), "cs1", "bob@example.com", "")
	if err != nil {
		t.Fatal(err)
	}
	r := only(t, seen)
	if r.Method != "POST" || r.Path != "/api/v1/cases/cs1/assignment" {
		t.Errorf("request = %s %s", r.Method, r.Path)
	}
	noKey(t, r)
	wantJSON(t, r.Body, `{"assignment":{"email":"bob@example.com"}}`)
	if got.Assignee == nil || got.Assignee.Email != "bob@example.com" {
		t.Errorf("assignee = %+v", got.Assignee)
	}

	c, seen = caseServer(t, 200, `{"data":`+caseJSON+`}`)
	if _, err := c.AssignCase(context.Background(), "cs1", "", "m1"); err != nil {
		t.Fatal(err)
	}
	r = only(t, seen)
	noKey(t, r)
	wantJSON(t, r.Body, `{"assignment":{"membership_id":"m1"}}`)

	c, seen = caseServer(t, 200, `{"data":`+caseNoAssigneeJSON+`}`)
	got, err = c.UnassignCase(context.Background(), "cs2")
	if err != nil {
		t.Fatal(err)
	}
	r = only(t, seen)
	if r.Method != "DELETE" || r.Path != "/api/v1/cases/cs2/assignment" {
		t.Errorf("request = %s %s", r.Method, r.Path)
	}
	noKey(t, r)
	if len(r.Body) != 0 {
		t.Errorf("unassign body = %q, want none", r.Body)
	}
	if got.Assignee != nil {
		t.Errorf("assignee = %+v, want nil", got.Assignee)
	}
}

func TestCloseAndReopenCase(t *testing.T) {
	for _, tc := range []struct {
		name   string
		call   func(*Client) (*Case, error)
		method string
	}{
		{"close", func(c *Client) (*Case, error) { return c.CloseCase(context.Background(), "cs1") }, "POST"},
		{"reopen", func(c *Client) (*Case, error) { return c.ReopenCase(context.Background(), "cs1") }, "DELETE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, seen := caseServer(t, 200, `{"data":`+caseJSON+`}`)
			got, err := tc.call(c)
			if err != nil {
				t.Fatal(err)
			}
			r := only(t, seen)
			if r.Method != tc.method || r.Path != "/api/v1/cases/cs1/closure" {
				t.Errorf("request = %s %s, want %s /api/v1/cases/cs1/closure", r.Method, r.Path, tc.method)
			}
			noKey(t, r)
			if len(r.Body) != 0 {
				t.Errorf("body = %q, want none", r.Body)
			}
			if got.ID != "cs1" {
				t.Errorf("case = %+v", got)
			}
		})
	}
}

func TestListCaseComments(t *testing.T) {
	const body = `{"data":[
		{"id":"cm1","case_id":"cs1","author":"customer","internal":false,"body":"Help","membership_id":null,"created_at":"2026-12-01T09:00:00Z"},
		{"id":"cm2","case_id":"cs1","author":"team","internal":true,"body":"Looking","membership_id":"m1","created_at":"2026-12-01T09:05:00Z"}
	],"has_more":true,"next_cursor":"cm2"}`
	c, seen := caseServer(t, 200, body)
	page, err := c.ListCaseComments(context.Background(), "cs1", 10, "cm0")
	if err != nil {
		t.Fatal(err)
	}
	r := only(t, seen)
	if r.Method != "GET" || r.Path != "/api/v1/cases/cs1/comments" {
		t.Errorf("request = %s %s", r.Method, r.Path)
	}
	noKey(t, r)
	if want := (url.Values{"limit": {"10"}, "cursor": {"cm0"}}); !reflect.DeepEqual(r.Query, want) {
		t.Errorf("query = %v, want %v", r.Query, want)
	}
	if !page.HasMore || page.NextCursor != "cm2" || len(page.Data) != 2 {
		t.Fatalf("page = %+v", page)
	}
	want := []CaseComment{
		{ID: "cm1", CaseID: "cs1", Author: "customer", Body: "Help", CreatedAt: "2026-12-01T09:00:00Z"},
		{ID: "cm2", CaseID: "cs1", Author: "team", Internal: true, Body: "Looking", MembershipID: strp("m1"), CreatedAt: "2026-12-01T09:05:00Z"},
	}
	if !reflect.DeepEqual(page.Data, want) {
		t.Errorf("comments = %+v\nwant %+v", page.Data, want)
	}

	c, seen = caseServer(t, 200, `{"data":[],"has_more":false,"next_cursor":null}`)
	page, err = c.ListCaseComments(context.Background(), "cs1", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if r := only(t, seen); len(r.Query) != 0 {
		t.Errorf("query = %v, want none", r.Query)
	}
	if page.NextCursor != "" {
		t.Errorf("next_cursor = %q", page.NextCursor)
	}
}

func TestCommentOnCase(t *testing.T) {
	const answer = `{"data":{"id":"cm3","case_id":"cs1","author":"team","internal":false,"body":"On it","membership_id":"m1","created_at":"2026-12-01T10:00:00Z"}}`
	for _, tc := range []struct {
		name string
		in   CaseCommentInput
		want string
	}{
		{"team reply", CaseCommentInput{Body: "On it"}, `{"comment":{"body":"On it"}}`},
		{"customer", CaseCommentInput{Body: "Thanks", Author: "customer"}, `{"comment":{"body":"Thanks","author":"customer"}}`},
		{"internal note", CaseCommentInput{Body: "Note", Internal: true}, `{"comment":{"body":"Note","internal":true}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, seen := caseServer(t, 201, answer)
			got, err := c.CommentOnCase(context.Background(), "cs1", tc.in)
			if err != nil {
				t.Fatal(err)
			}
			r := only(t, seen)
			if r.Method != "POST" || r.Path != "/api/v1/cases/cs1/comments" {
				t.Errorf("request = %s %s", r.Method, r.Path)
			}
			noKey(t, r)
			wantJSON(t, r.Body, tc.want)
			want := CaseComment{ID: "cm3", CaseID: "cs1", Author: "team", Body: "On it", MembershipID: strp("m1"), CreatedAt: "2026-12-01T10:00:00Z"}
			if !reflect.DeepEqual(*got, want) {
				t.Errorf("comment = %+v\nwant %+v", *got, want)
			}
		})
	}
}

// TestCaseIDsPathEscaped: an id with a "/" stays one path segment, as
// GetContact's does.
func TestCaseIDsPathEscaped(t *testing.T) {
	c, seen := caseServer(t, 200, `{"data":`+caseJSON+`}`)
	ctx := context.Background()
	_, _ = c.GetCase(ctx, "a/b")
	_, _ = c.UpdateCase(ctx, "a/b", CaseUpdateInput{Subject: strp("x")})
	_, _ = c.AssignCase(ctx, "a/b", "bob@example.com", "")
	_, _ = c.UnassignCase(ctx, "a/b")
	_, _ = c.CloseCase(ctx, "a/b")
	_, _ = c.ReopenCase(ctx, "a/b")
	_, _ = c.CommentOnCase(ctx, "a/b", CaseCommentInput{Body: "x"})
	_, _ = c.ListCaseComments(ctx, "a/b", 0, "")
	var uris []string
	for _, r := range *seen {
		uris = append(uris, r.RequestURI)
	}
	want := []string{
		"/api/v1/cases/a%2Fb", "/api/v1/cases/a%2Fb",
		"/api/v1/cases/a%2Fb/assignment", "/api/v1/cases/a%2Fb/assignment",
		"/api/v1/cases/a%2Fb/closure", "/api/v1/cases/a%2Fb/closure",
		"/api/v1/cases/a%2Fb/comments", "/api/v1/cases/a%2Fb/comments",
	}
	if !reflect.DeepEqual(uris, want) {
		t.Errorf("request URIs = %q\nwant %q", uris, want)
	}
}
