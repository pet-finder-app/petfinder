//go:build e2e

package e2e

import (
	"net/http"
	"strings"
	"testing"
)

type qaMessage struct {
	SenderID string `json:"sender_id"`
	Body     string `json:"body"`
}

func conversationMessages(t *testing.T, u user, conversationID string) []qaMessage {
	t.Helper()
	var page struct {
		Items []qaMessage `json:"items"`
	}
	u.do(http.MethodGet, "/v1/conversations/"+conversationID+"/messages", nil, http.StatusOK, &page)
	return page.Items
}

func screeningAnswers(plan string) map[string]any {
	return map[string]any{
		"housing": "Casa com quintal", "household": "Duas pessoas adultas", "experience": "Já tive cães",
		"care_plan": plan, "has_other_animals": false, "accepts_follow_up": true,
	}
}

// A request for more information reaches the adopter in the chat and in the
// notification, the adopter can edit the screening again, and the
// organization hears back.
func TestMoreInformationRoundTrip(t *testing.T) {
	s := newAdoptionSetup(t)
	app := "/v1/applications/" + s.applicationID
	s.adopter.do(http.MethodPut, app+"/screening", screeningAnswers("Passeios diários e veterinário anual."), http.StatusOK, nil)
	reason := "Conte como é a rotina de passeios"
	s.owner.do(http.MethodPost, app+"/decision", map[string]any{"decision": "needs_information", "reason": reason}, http.StatusOK, nil)

	messages := conversationMessages(t, s.adopter, s.conversationID)
	if len(messages) == 0 || !strings.Contains(messages[0].Body, reason) || messages[0].SenderID != s.owner.User.ID {
		t.Fatalf("decision message missing from chat: %+v", messages)
	}
	var notifications struct {
		Items []struct {
			Event string `json:"event"`
			Body  string `json:"body"`
		} `json:"items"`
	}
	s.adopter.do(http.MethodGet, "/v1/notifications?page_size=100", nil, http.StatusOK, &notifications)
	found := false
	for _, n := range notifications.Items {
		found = found || (n.Event == "more_information_requested" && strings.Contains(n.Body, reason))
	}
	if !found {
		t.Fatalf("more-information notification lacks the reason: %+v", notifications.Items)
	}
	s.owner.do(http.MethodGet, "/v1/notifications?audience=organization&page_size=100", nil, http.StatusOK, &notifications)
	found = false
	for _, n := range notifications.Items {
		found = found || (n.Event == "more_information_requested" && strings.Contains(n.Body, reason))
	}
	if !found {
		t.Fatalf("organization more-information notification lacks the reason: %+v", notifications.Items)
	}

	var screening struct {
		Version int `json:"version"`
	}
	s.adopter.do(http.MethodPut, app+"/screening", screeningAnswers("Passeios de manhã e à noite, todos os dias."), http.StatusOK, &screening)
	if screening.Version != 2 {
		t.Fatalf("edited screening version = %d", screening.Version)
	}
	var detail struct {
		Application struct{ Status string } `json:"application"`
		History     []struct {
			ToStatus string `json:"to_status"`
		} `json:"history"`
	}
	s.owner.do(http.MethodGet, app, nil, http.StatusOK, &detail)
	if detail.Application.Status != "screening" || detail.History[0].ToStatus != "screening" {
		t.Fatalf("answering did not return the request to screening: %+v", detail)
	}
	var orgNotifications struct {
		Items []struct {
			Title string `json:"title"`
		} `json:"items"`
	}
	s.owner.do(http.MethodGet, "/v1/notifications?page_size=100", nil, http.StatusOK, &orgNotifications)
	if len(orgNotifications.Items) == 0 || orgNotifications.Items[0].Title != "Informações recebidas" {
		t.Fatalf("organization not told about the answer: %+v", orgNotifications.Items)
	}
	// Editing once more keeps working.
	s.adopter.do(http.MethodPut, app+"/screening", screeningAnswers("Passeios e brincadeiras todos os dias."), http.StatusOK, nil)
}

// Rejection posts the reason and closes the conversation for both sides.
func TestRejectionClosesConversation(t *testing.T) {
	s := newAdoptionSetup(t)
	s.owner.do(http.MethodPost, "/v1/applications/"+s.applicationID+"/decision", map[string]any{"decision": "rejected", "reason": "Perfil incompatível"}, http.StatusOK, nil)
	if messages := conversationMessages(t, s.adopter, s.conversationID); len(messages) == 0 || !strings.Contains(messages[0].Body, "Perfil incompatível") {
		t.Fatalf("rejection message missing: %+v", messages)
	}
	path := "/v1/conversations/" + s.conversationID + "/messages"
	s.adopter.do(http.MethodPost, path, map[string]any{"body": "Posso tentar de novo?"}, http.StatusForbidden, nil)
	s.owner.do(http.MethodPost, path, map[string]any{"body": "Obrigado pelo interesse"}, http.StatusForbidden, nil)
	var detail struct {
		Conversations []struct{ Status string } `json:"conversations"`
	}
	s.adopter.do(http.MethodGet, "/v1/applications/"+s.applicationID, nil, http.StatusOK, &detail)
	if len(detail.Conversations) != 1 || detail.Conversations[0].Status != "closed" {
		t.Fatalf("conversation after rejection: %+v", detail.Conversations)
	}
}

// The approved adopter keeps access to the animal; others learn why it left
// the listing instead of a bare "not found".
func TestApprovedAdopterSeesAnimalInAdoption(t *testing.T) {
	s := newAdoptionSetup(t)
	s.owner.do(http.MethodPost, "/v1/applications/"+s.applicationID+"/decision", map[string]any{"decision": "approved", "reason": "Perfil adequado"}, http.StatusOK, nil)
	var a struct{ Animal animal }
	s.adopter.do(http.MethodGet, "/v1/animals/"+s.animal.ID, nil, http.StatusOK, &a)
	if a.Animal.Status != "adoption_in_progress" {
		t.Fatalf("status = %q", a.Animal.Status)
	}
	var problem struct {
		Code string `json:"code"`
	}
	registerUser(t).do(http.MethodGet, "/v1/animals/"+s.animal.ID, nil, http.StatusGone, &problem)
	if problem.Code != "animal_in_adoption" {
		t.Fatalf("code = %q", problem.Code)
	}

	var archived animal
	s.owner.do(http.MethodPost, "/v1/animals", animalRequest(s.org.ID, s.city), http.StatusCreated, &archived)
	s.owner.do(http.MethodPost, "/v1/animals/"+archived.ID+"/archive", map[string]any{"reason": "Animal transferido"}, http.StatusOK, nil)
	client{t: t}.do(http.MethodGet, "/v1/animals/"+archived.ID, nil, http.StatusGone, &problem)
	if problem.Code != "animal_archived" {
		t.Fatalf("archived code = %q", problem.Code)
	}
}

// A verified organization cannot send itself back to review by submitting
// evidence again.
func TestVerifiedOrganizationKeepsVerification(t *testing.T) {
	owner := registerUser(t)
	org := createOrganization(t, owner, "Cidade "+unique())
	verifyOrganization(t, registerAdmin(t), org.ID)
	var problem struct {
		Code string `json:"code"`
	}
	owner.do(http.MethodPost, "/v1/organizations/"+org.ID+"/verification-submissions", map[string]any{"documents": []string{"https://example.com/registro.pdf"}}, http.StatusConflict, &problem)
	if problem.Code != "already_verified" {
		t.Fatalf("code = %q", problem.Code)
	}
	var current organization
	owner.do(http.MethodGet, "/v1/organizations/"+org.ID, nil, http.StatusOK, &current)
	if current.VerificationStatus != "verified" {
		t.Fatalf("status = %q", current.VerificationStatus)
	}
}

// Members hear about new followers and referred animals.
func TestOrganizationNotifiedOfFollowersAndReferrals(t *testing.T) {
	owner, person := registerUser(t), registerUser(t)
	city := "Cidade " + unique()
	org := createOrganization(t, owner, city)
	verifyOrganization(t, registerAdmin(t), org.ID)
	person.do(http.MethodPut, "/v1/organizations/"+org.ID+"/follow", nil, http.StatusNoContent, nil)
	var referred animal
	person.do(http.MethodPost, "/v1/animals", animalRequest(org.ID, city), http.StatusCreated, &referred)
	var notifications struct {
		Items []struct {
			Kind      string `json:"kind"`
			SubjectID string `json:"subject_id"`
			Title     string `json:"title"`
		} `json:"items"`
	}
	owner.do(http.MethodGet, "/v1/notifications?audience=organization&organization_id="+org.ID, nil, http.StatusOK, &notifications)
	kinds := map[string]bool{}
	for _, n := range notifications.Items {
		kinds[n.Kind] = true
		if n.Kind == "animal_submission" && n.SubjectID != referred.ID {
			t.Fatalf("referral subject = %s", n.SubjectID)
		}
	}
	if !kinds["follower"] || !kinds["animal_submission"] {
		t.Fatalf("notifications = %+v", notifications.Items)
	}
}

// Archiving an animal removes it from people's favorites.
func TestArchivedAnimalLeavesFavorites(t *testing.T) {
	s := newAdoptionSetup(t)
	var archived animal
	s.owner.do(http.MethodPost, "/v1/animals", animalRequest(s.org.ID, s.city), http.StatusCreated, &archived)
	s.adopter.do(http.MethodPut, "/v1/animals/"+archived.ID+"/preference", map[string]any{"value": "liked"}, http.StatusOK, nil)
	s.owner.do(http.MethodPost, "/v1/animals/"+archived.ID+"/archive", map[string]any{"reason": "Animal transferido"}, http.StatusOK, nil)
	var favorites struct {
		Items []struct{ ID string } `json:"items"`
		Page  struct{ Total int }   `json:"page"`
	}
	s.adopter.do(http.MethodGet, "/v1/preferences?value=liked", nil, http.StatusOK, &favorites)
	for _, item := range favorites.Items {
		if item.ID == archived.ID {
			t.Fatal("archived animal still in favorites")
		}
	}
	if favorites.Page.Total != len(favorites.Items) {
		t.Fatalf("total %d for %d items", favorites.Page.Total, len(favorites.Items))
	}
}
