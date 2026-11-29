//go:build e2e

package e2e

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// Follow-ups can be rescheduled and cancelled by the organization only, and a
// cancelled follow-up accepts no reports.
func TestFollowupRescheduleAndCancel(t *testing.T) {
	s := newAdoptionSetup(t)
	completeAdoption(t, s)
	var task struct {
		ID, Status         string
		DueAt              time.Time `json:"due_at"`
		CancellationReason *string   `json:"cancellation_reason"`
	}
	s.owner.do(http.MethodPost, "/v1/applications/"+s.applicationID+"/follow-ups", map[string]any{"due_at": time.Now().Add(72 * time.Hour), "instructions": "Envie fotos do animal"}, http.StatusCreated, &task)
	path := "/v1/follow-ups/" + task.ID
	later := time.Now().Add(240 * time.Hour).UTC().Truncate(time.Second)
	s.adopter.do(http.MethodPatch, path, map[string]any{"due_at": later}, http.StatusForbidden, nil)
	s.owner.do(http.MethodPatch, path, map[string]any{"due_at": time.Now().Add(-time.Hour)}, http.StatusUnprocessableEntity, nil)
	s.owner.do(http.MethodPatch, path, map[string]any{"due_at": later, "instructions": "Envie fotos e conte como está a adaptação"}, http.StatusOK, &task)
	if !task.DueAt.Equal(later) {
		t.Fatalf("due_at = %v, want %v", task.DueAt, later)
	}
	s.adopter.do(http.MethodPost, path+"/cancellation", map[string]any{"reason": "Não quero mais"}, http.StatusForbidden, nil)
	s.owner.do(http.MethodPost, path+"/cancellation", map[string]any{"reason": "Acompanhamento feito por visita presencial"}, http.StatusOK, &task)
	if task.Status != "cancelled" || task.CancellationReason == nil {
		t.Fatalf("follow-up after cancellation = %+v", task)
	}
	s.adopter.do(http.MethodPost, path+"/reports", map[string]any{"notes": "O animal está ótimo e adaptado à casa", "welfare_status": "good"}, http.StatusConflict, nil)
	s.owner.do(http.MethodPatch, path, map[string]any{"instructions": "Tarde demais para mudar"}, http.StatusConflict, nil)
	s.owner.do(http.MethodPost, path+"/cancellation", map[string]any{"reason": "Cancelar de novo"}, http.StatusConflict, nil)
}

// Completed adoptions may still record an agreement, and whoever handles
// applications can publish the templates they use.
func TestAgreementAfterCompletionAndTemplatePermissions(t *testing.T) {
	s := newAdoptionSetup(t)
	representative := registerUser(t)
	s.owner.do(http.MethodPost, "/v1/organizations/"+s.org.ID+"/members", map[string]any{"email": representative.User.Email, "role": "representative"}, http.StatusCreated, nil)
	representative.do(http.MethodPut, "/v1/me/organizations/"+s.org.ID+"/membership", map[string]any{"decision": "accepted"}, http.StatusOK, nil)
	var template struct{ ID string }
	representative.do(http.MethodPost, "/v1/organizations/"+s.org.ID+"/agreement-templates", map[string]any{"kind": "adoption", "body": "{{user_name}} adota {{animal_name}} junto à {{organization_name}} em {{date}}."}, http.StatusCreated, &template)
	completeAdoption(t, s)
	var agreement struct{ ID string }
	s.owner.do(http.MethodPost, "/v1/applications/"+s.applicationID+"/agreement", map[string]any{"template_id": template.ID, "representative_id": s.owner.User.ID}, http.StatusCreated, &agreement)
	if agreement.ID == "" {
		t.Fatal("agreement not created after completion")
	}
}

// Responses carry the display names clients show, and notifications carry
// enough context to link to their case.
func TestDisplayNamesAndNotificationContext(t *testing.T) {
	s := newAdoptionSetup(t)
	var post struct {
		OrganizationName string `json:"organization_name"`
	}
	s.owner.do(http.MethodPost, "/v1/organizations/"+s.org.ID+"/posts", map[string]any{"body": "Feira de adoção"}, http.StatusCreated, &post)
	if post.OrganizationName != s.org.Name {
		t.Fatalf("post organization_name = %q", post.OrganizationName)
	}
	s.owner.do(http.MethodPut, "/v1/organizations/"+s.org.ID+"/payment-details", map[string]any{"method": "pix", "instructions": "Doe pelo PIX", "pix_key": "doe@example.com", "account_holder": "ONG", "published": true}, http.StatusOK, nil)
	var donation struct {
		ID               string
		OrganizationName string `json:"organization_name"`
	}
	s.adopter.do(http.MethodPost, "/v1/organizations/"+s.org.ID+"/donations", map[string]any{"amount_cents": 1000, "transferred_at": time.Now().Add(-time.Minute), "anonymous": false}, http.StatusCreated, &donation)
	if donation.OrganizationName != s.org.Name {
		t.Fatalf("donation organization_name = %q", donation.OrganizationName)
	}

	type notification struct {
		Kind          string  `json:"kind"`
		SubjectID     string  `json:"subject_id"`
		Event         string  `json:"event"`
		Title         string  `json:"title"`
		Body          string  `json:"body"`
		ApplicationID *string `json:"application_id"`
		Audience      string  `json:"audience"`
		Organization  *struct {
			ID          string `json:"id"`
			DisplayName string `json:"display_name"`
			Slug        string `json:"slug"`
		} `json:"organization"`
		Animal *struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			Species string `json:"species"`
		} `json:"animal"`
		Person *struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"person"`
		Details struct {
			AmountCents    *int64  `json:"amount_cents"`
			PreviousStatus *string `json:"previous_status"`
		} `json:"details"`
		ReadAt *string `json:"read_at"`
	}
	var notifications struct {
		Items []notification      `json:"items"`
		Page  struct{ Total int } `json:"page"`
	}
	var adopter struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	s.adopter.do(http.MethodGet, "/v1/me", nil, http.StatusOK, &adopter)
	s.owner.do(http.MethodGet, "/v1/notifications?page_size=100", nil, http.StatusOK, &notifications)
	var application, donated *notification
	for i, n := range notifications.Items {
		if n.Kind == "application" && n.Event == "submitted" {
			application = &notifications.Items[i]
		}
		if n.Kind == "donation" {
			donated = &notifications.Items[i]
		}
	}
	if application == nil || application.ApplicationID == nil || *application.ApplicationID != s.applicationID || application.Audience != "organization" {
		t.Fatalf("organization application notification lacks context: %+v", notifications.Items)
	}
	if application.Title != "Novo pedido de adoção" || !strings.Contains(application.Body, adopter.Name) || !strings.Contains(application.Body, "Bolinha") {
		t.Fatalf("application notification text = %q / %q", application.Title, application.Body)
	}
	if application.Organization == nil || application.Organization.ID != s.org.ID || application.Organization.DisplayName != s.org.Name || application.Organization.Slug == "" {
		t.Fatalf("application notification lacks its organization: %+v", application.Organization)
	}
	if application.Animal == nil || application.Animal.ID != s.animal.ID || application.Animal.Name != "Bolinha" || application.Animal.Species == "" {
		t.Fatalf("application notification lacks its animal: %+v", application.Animal)
	}
	if application.Person == nil || application.Person.ID != adopter.ID || application.Person.Name != adopter.Name {
		t.Fatalf("application notification lacks its adopter: %+v", application.Person)
	}
	if donated != nil && (donated.Animal != nil || donated.Person == nil || donated.Details.AmountCents == nil || *donated.Details.AmountCents != 1000) {
		t.Fatalf("donation notification metadata = %+v", donated)
	}
	if donated == nil || donated.Audience != "organization" || donated.Event != "reported" || !strings.Contains(donated.Body, "R$ 10,00") || !strings.Contains(donated.Body, adopter.Name) {
		t.Fatalf("donation notification lacks context: %+v", donated)
	}

	// The adopter's own side names the organization instead.
	s.adopter.do(http.MethodGet, "/v1/notifications?page_size=100&audience=requester", nil, http.StatusOK, &notifications)
	sawDonor := false
	for _, n := range notifications.Items {
		if n.Audience != "requester" {
			t.Fatalf("audience filter returned %+v", n)
		}
		if n.Kind == "donation" {
			sawDonor = n.Title == "Doação registrada" && strings.Contains(n.Body, s.org.Name) && n.Organization != nil && n.Organization.ID == s.org.ID
		}
	}
	if !sawDonor {
		t.Fatalf("donor notification lacks context: %+v", notifications.Items)
	}

	// Filters narrow lists, unread counts and mark-all-read alike.
	other := createOrganization(t, s.owner, "Outra "+unique())
	s.owner.do(http.MethodGet, "/v1/notifications?organization_id="+other.ID, nil, http.StatusOK, &notifications)
	if notifications.Page.Total != 0 {
		t.Fatalf("organization filter returned %d notifications of another organization", notifications.Page.Total)
	}
	s.owner.do(http.MethodGet, "/v1/notifications?audience=organization&organization_id="+s.org.ID, nil, http.StatusOK, &notifications)
	if notifications.Page.Total == 0 {
		t.Fatal("organization filter dropped the organization's notifications")
	}
	s.owner.do(http.MethodGet, "/v1/notifications?audience=someone", nil, http.StatusUnprocessableEntity, nil)
	var count struct{ Count int }
	s.adopter.do(http.MethodGet, "/v1/notifications/unread?audience=organization", nil, http.StatusOK, &count)
	if count.Count != 0 {
		t.Fatalf("adopter has %d unread organization notifications", count.Count)
	}
	s.owner.do(http.MethodPut, "/v1/notifications/read?organization_id="+other.ID, nil, http.StatusNoContent, nil)
	s.owner.do(http.MethodGet, "/v1/notifications/unread?organization_id="+s.org.ID, nil, http.StatusOK, &count)
	if count.Count == 0 {
		t.Fatal("marking another organization read cleared this one")
	}
	s.owner.do(http.MethodPut, "/v1/notifications/read?organization_id="+s.org.ID, nil, http.StatusNoContent, nil)
	s.owner.do(http.MethodGet, "/v1/notifications/unread?organization_id="+s.org.ID, nil, http.StatusOK, &count)
	if count.Count != 0 {
		t.Fatalf("%d organization notifications still unread", count.Count)
	}

	// Messages have their own unread counts and create no notifications.
	s.owner.do(http.MethodPost, "/v1/conversations/"+s.conversationID+"/messages", map[string]any{"body": "Olá! Vamos conversar."}, http.StatusCreated, nil)
	s.adopter.do(http.MethodGet, "/v1/notifications?page_size=100", nil, http.StatusOK, &notifications)
	for _, n := range notifications.Items {
		if n.Kind == "message" {
			t.Fatalf("a message created a notification: %+v", n)
		}
	}
}

// Surrender responses name both parties and the actor of each history entry.
func TestSurrenderDisplayNames(t *testing.T) {
	s := newAdoptionSetup(t)
	completeAdoption(t, s)
	var surrender struct {
		RequesterName    string `json:"requester_name"`
		OrganizationName string `json:"organization_name"`
		History          []struct {
			ActorName string `json:"actor_name"`
		} `json:"history"`
	}
	s.adopter.do(http.MethodPost, "/v1/surrenders", map[string]any{"organization_id": s.org.ID, "kind": "return", "application_id": s.applicationID, "reason": "Mudança de cidade impede continuar os cuidados"}, http.StatusCreated, &surrender)
	if surrender.RequesterName == "" || surrender.OrganizationName != s.org.Name {
		t.Fatalf("surrender names = %q / %q", surrender.RequesterName, surrender.OrganizationName)
	}
	for _, h := range surrender.History {
		if h.ActorName == "" {
			t.Fatal("history entry without actor_name")
		}
	}
}

// A conversation is listed before anyone writes in it, with an empty preview.
func TestConversationListsWithoutMessages(t *testing.T) {
	s := newAdoptionSetup(t)
	type conversations struct {
		Items []struct {
			ID              string  `json:"id"`
			LastMessageBody string  `json:"last_message_body"`
			LastMessageAt   *string `json:"last_message_at"`
		} `json:"items"`
	}
	for name, list := range map[string]func(*conversations){
		"organization": func(v *conversations) {
			s.owner.do(http.MethodGet, "/v1/conversations?organization_id="+s.org.ID, nil, http.StatusOK, v)
		},
		"adopter": func(v *conversations) { s.adopter.do(http.MethodGet, "/v1/conversations", nil, http.StatusOK, v) },
	} {
		var v conversations
		list(&v)
		if len(v.Items) != 1 || v.Items[0].ID != s.conversationID || v.Items[0].LastMessageBody != "" || v.Items[0].LastMessageAt != nil {
			t.Fatalf("%s conversations = %+v", name, v.Items)
		}
	}
}
