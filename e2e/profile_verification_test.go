//go:build e2e

package e2e

import (
	"testing"
	"time"
)

func TestProfileAndVerification(t *testing.T) {
	u, stranger, admin := registerUser(t), registerUser(t), registerAdmin(t)
	profile := map[string]any{"cpf": "52998224725", "birth_date": "1990-05-12", "occupation": "Teacher", "biography": "I care for animals", "housing": "House", "social_links": []string{"https://example.com/me"}, "documents": []string{"https://example.com/id.pdf"}, "address": map[string]any{"postal_code": "50000-000", "street": "Main Street"}}
	var result struct {
		Profile            struct{ CPF, Occupation string }
		VerificationStatus string `json:"verification_status"`
	}
	u.do("PATCH", "/v1/me", map[string]any{"profile": profile}, 200, &result)
	if result.Profile.CPF != "52998224725" || result.Profile.Occupation != "Teacher" {
		t.Fatal("profile fields were not persisted")
	}
	u.do("PATCH", "/v1/me", map[string]any{"profile": map[string]any{"cpf": "11111111111"}}, 422, nil)
	evidence := map[string]any{"documents": []string{"https://example.com/id.pdf"}, "notes": "Evidence for review"}
	var v struct{ ID, Status string }
	u.do("POST", "/v1/me/verification", evidence, 201, &v)
	u.do("POST", "/v1/me/verification", evidence, 409, nil)
	u.do("GET", "/v1/me/verification/requirements", nil, 200, nil)
	stranger.do("GET", "/v1/verifications", nil, 403, nil)
	admin.do("GET", "/v1/verifications", nil, 200, nil)
	var review struct {
		DisplayName string `json:"display_name"`
		Documents   []struct {
			URL      string `json:"url"`
			ByteSize *int64 `json:"byte_size"`
		} `json:"documents"`
	}
	admin.do("GET", "/v1/verifications/"+v.ID, nil, 200, &review)
	if review.DisplayName == "" || len(review.Documents) == 0 {
		t.Fatalf("review lacks the display name or documents: %+v", review)
	}
	// External evidence URLs carry no Go file details.
	if review.Documents[0].ByteSize != nil {
		t.Fatalf("external document reported a size: %+v", review.Documents[0])
	}
	stranger.do("POST", "/v1/verifications/"+v.ID+"/decision", map[string]any{"decision": "approved", "reason": "Identity checked"}, 403, nil)
	admin.do("POST", "/v1/verifications/"+v.ID+"/decision", map[string]any{"decision": "under_review", "reason": "Checking documents"}, 200, nil)
	admin.do("POST", "/v1/verifications/"+v.ID+"/decision", map[string]any{"decision": "approved", "reason": "Identity checked"}, 200, nil)
	var queue struct {
		Page struct{ Total int } `json:"page"`
	}
	admin.do("GET", "/v1/verifications", nil, 200, &queue)
	all := queue.Page.Total
	byStatus := 0
	for _, status := range []string{"submitted", "under_review", "approved", "rejected"} {
		admin.do("GET", "/v1/verifications?status="+status, nil, 200, &queue)
		byStatus += queue.Page.Total
	}
	if all == 0 || all != byStatus {
		t.Fatalf("unfiltered queue lists %d submissions, statuses add up to %d", all, byStatus)
	}
	var sorted struct {
		Items []struct {
			Verification struct {
				CreatedAt time.Time `json:"created_at"`
			} `json:"verification"`
		} `json:"items"`
	}
	for sort, newestFirst := range map[string]bool{"": true, "newest": true, "oldest": false} {
		admin.do("GET", "/v1/verifications?page_size=100&sort="+sort, nil, 200, &sorted)
		for i := 1; i < len(sorted.Items); i++ {
			previous, current := sorted.Items[i-1].Verification.CreatedAt, sorted.Items[i].Verification.CreatedAt
			if newestFirst && current.After(previous) || !newestFirst && current.Before(previous) {
				t.Fatalf("sort=%q lists %s after %s", sort, current, previous)
			}
		}
	}
	admin.do("GET", "/v1/verifications?sort=random", nil, 422, nil)
	u.do("GET", "/v1/me", nil, 200, &result)
	if result.VerificationStatus != "verified" {
		t.Fatal("verification did not update profile")
	}
	org := createOrganization(t, u, "City "+unique())
	u.do("PATCH", "/v1/organizations/"+org.ID, map[string]any{"slug": "shelter-" + unique(), "profile": map[string]any{"type": "shelter", "capacity": 50}, "private_profile": map[string]any{"representative_name": "Test Person", "documents": []string{"https://example.com/registration.pdf"}}}, 200, nil)
	u.do("POST", "/v1/organizations/"+org.ID+"/verification-submissions", evidence, 201, &v)
	stranger.do("GET", "/v1/organizations/"+org.ID+"/verification-submissions", nil, 403, nil)
	admin.do("POST", "/v1/verifications/"+v.ID+"/decision", map[string]any{"decision": "approved", "reason": "Registration and representative checked"}, 200, nil)
	var public map[string]any
	client{t: t}.do("GET", "/v1/organizations/"+org.ID, nil, 200, &public)
	if _, exists := public["private_profile"]; exists {
		t.Fatal("private organization profile leaked")
	}
}

func TestVerificationCannotApproveChangedIdentity(t *testing.T) {
	u, admin := registerUser(t), registerAdmin(t)
	var v struct{ ID string }
	u.do("POST", "/v1/me/verification", map[string]any{"documents": []string{"https://example.com/id.pdf"}}, 201, &v)
	u.do("PATCH", "/v1/me", map[string]any{"profile": map[string]any{"occupation": "Changed profile"}}, 200, nil)
	admin.do("POST", "/v1/verifications/"+v.ID+"/decision", map[string]any{"decision": "approved", "reason": "Attempt to approve stale evidence"}, 409, nil)
	admin.do("POST", "/v1/verifications/"+v.ID+"/decision", map[string]any{"decision": "rejected", "reason": "Please submit current identity evidence"}, 200, nil)
}

// Submitting new evidence must not lift a suspension; only an administrator can.
func TestSuspendedOrganizationStaysSuspendedUntilReviewed(t *testing.T) {
	owner, admin := registerUser(t), registerAdmin(t)
	org := createOrganization(t, owner, "City "+unique())
	verifyOrganization(t, admin, org.ID)
	admin.do("POST", "/v1/organizations/"+org.ID+"/verification", map[string]any{"decision": "suspended", "reason": "Pending fraud investigation"}, 200, nil)
	var v struct{ ID string }
	owner.do("POST", "/v1/organizations/"+org.ID+"/verification-submissions", map[string]any{"documents": []string{"https://example.com/registration.pdf"}}, 201, &v)
	var current struct {
		VerificationStatus string `json:"verification_status"`
	}
	owner.do("GET", "/v1/organizations/"+org.ID, nil, 200, &current)
	if current.VerificationStatus != "suspended" {
		t.Fatalf("status after resubmission = %q, want suspended", current.VerificationStatus)
	}
	admin.do("POST", "/v1/verifications/"+v.ID+"/decision", map[string]any{"decision": "approved", "reason": "Investigation closed"}, 200, nil)
	owner.do("GET", "/v1/organizations/"+org.ID, nil, 200, &current)
	if current.VerificationStatus != "verified" {
		t.Fatalf("status after approval = %q, want verified", current.VerificationStatus)
	}
}

// Applicants see the file details of documents they uploaded themselves, but a
// media URL belonging to someone else discloses nothing in their history.
func TestVerificationHistoryDocumentDetails(t *testing.T) {
	u, other := registerUser(t), registerUser(t)
	own, foreign := uploadPNG(t, u, "document"), uploadPNG(t, other, "document")
	documents := []string{own.URL, foreign.URL, "https://example.com/id.pdf"}
	u.do("POST", "/v1/me/verification", map[string]any{"documents": documents}, 201, nil)
	var history struct {
		Items []struct {
			Documents []struct {
				URL         string  `json:"url"`
				Filename    *string `json:"filename"`
				ContentType *string `json:"content_type"`
				ByteSize    *int64  `json:"byte_size"`
			} `json:"documents"`
		} `json:"items"`
	}
	u.do("GET", "/v1/me/verification", nil, 200, &history)
	if len(history.Items) != 1 || len(history.Items[0].Documents) != len(documents) {
		t.Fatalf("history does not list every document: %+v", history)
	}
	got := history.Items[0].Documents
	for i, document := range got {
		if document.URL != documents[i] {
			t.Fatalf("document %d out of order: %s", i, document.URL)
		}
	}
	if got[0].Filename == nil || *got[0].Filename != "image.png" || got[0].ContentType == nil || got[0].ByteSize == nil || *got[0].ByteSize == 0 {
		t.Fatalf("own upload lacks its file details: %+v", got[0])
	}
	if got[1].Filename != nil || got[1].ByteSize != nil {
		t.Fatalf("another person's upload disclosed its details: %+v", got[1])
	}
	if got[2].Filename != nil || got[2].ByteSize != nil {
		t.Fatalf("external document reported file details: %+v", got[2])
	}
}
