package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/pet-finder-app/petfinder-api/internal/auth"
	"github.com/pet-finder-app/petfinder-api/internal/database"
	"github.com/pet-finder-app/petfinder-api/internal/domain"
	"github.com/pet-finder-app/petfinder-api/internal/moderation"
)

func (s *Server) listApplications(w http.ResponseWriter, r *http.Request) {
	actor, _ := subjectUUID(r)
	offset, size, page := pagination(r)
	statusValue := strings.TrimSpace(r.URL.Query().Get("status"))
	var status *string
	if statusValue != "" {
		status = &statusValue
	}
	var animalID pgtype.UUID
	if raw := strings.TrimSpace(r.URL.Query().Get("animal_id")); raw != "" {
		var ok bool
		if animalID, ok = pathUUIDValue(raw); !ok {
			invalidPath(w)
			return
		}
	}
	if rawOrg := strings.TrimSpace(r.URL.Query().Get("organization_id")); rawOrg != "" {
		orgID, ok := pathUUIDValue(rawOrg)
		if !ok {
			invalidPath(w)
			return
		}
		member, allowed := s.activeMember(r, orgID, actor)
		if !hasRole(r, auth.RoleAdmin) && (!allowed || !member.CanManageApplications) {
			writeServiceError(w, ErrForbidden)
			return
		}
		items, err := s.queries.ListOrganizationApplications(r.Context(), database.ListOrganizationApplicationsParams{OrganizationID: orgID, Status: status, AnimalID: animalID, PageOffset: offset, PageSize: size})
		if err != nil {
			handleDBError(w, err)
			return
		}
		total, err := s.queries.CountOrganizationApplications(r.Context(), database.CountOrganizationApplicationsParams{OrganizationID: orgID, Status: status, AnimalID: animalID})
		if err != nil {
			handleDBError(w, err)
			return
		}
		page.Total = int(total)
		writeJSON(w, http.StatusOK, collectionResponse[database.ListOrganizationApplicationsRow]{Items: items, Page: page})
		return
	}
	items, err := s.queries.ListAdopterApplications(r.Context(), database.ListAdopterApplicationsParams{AdopterID: actor, Status: status, PageOffset: offset, PageSize: size})
	if err != nil {
		handleDBError(w, err)
		return
	}
	total, err := s.queries.CountAdopterApplications(r.Context(), database.CountAdopterApplicationsParams{AdopterID: actor, Status: status})
	if err != nil {
		handleDBError(w, err)
		return
	}
	page.Total = int(total)
	writeJSON(w, http.StatusOK, collectionResponse[database.ListAdopterApplicationsRow]{Items: items, Page: page})
}

func (s *Server) createApplication(w http.ResponseWriter, r *http.Request) {
	actor, _ := subjectUUID(r)
	var request applicationRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	animalID, ok := pathUUIDValue(request.AnimalID)
	if !ok {
		invalidPath(w)
		return
	}
	request.Introduction = strings.TrimSpace(request.Introduction)
	if len(request.Introduction) < 20 || len(request.Introduction) > 3000 {
		writeProblem(w, http.StatusUnprocessableEntity, "Validation failed", "introduction must contain between 20 and 3000 characters", nil)
		return
	}
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		writeServiceError(w, err)
		return
	}
	defer rollbackTransaction(r.Context(), tx)
	q := database.New(tx)
	if _, err = tx.Exec(r.Context(), "SELECT id FROM animals WHERE id=$1 FOR UPDATE", animalID); err != nil {
		handleDBError(w, err)
		return
	}
	application, err := q.CreateAdoptionApplication(r.Context(), database.CreateAdoptionApplicationParams{AdopterID: actor, ApplicantMessage: request.Introduction, AnimalID: animalID})
	if err != nil {
		// Only a withdrawn request lets the same person apply again.
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.ConstraintName == "adoption_applications_adopter_animal_uidx" {
			writeProblem(w, http.StatusConflict, "Conflict", "you already have an adoption request for this animal; only a withdrawn request allows a new one", nil)
			return
		}
		handleDBError(w, err)
		return
	}
	conversation, err := q.CreateAdopterConversation(r.Context(), application.ID)
	if err != nil {
		handleDBError(w, err)
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, applicationCreatedResponse{Application: application, ConversationID: uuidString(conversation.ID)})
}

func (s *Server) applicationAccess(r *http.Request, application database.GetAdoptionApplicationByIDRow, manage bool) bool {
	actor, ok := subjectUUID(r)
	if !ok {
		return false
	}
	if hasRole(r, auth.RoleAdmin) {
		return true
	}
	if !manage && actor == application.AdopterID {
		return true
	}
	member, allowed := s.activeMember(r, application.OrganizationID, actor)
	return allowed && (!manage || member.CanManageApplications)
}

func (s *Server) getApplication(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(r, "applicationId")
	if !ok {
		invalidPath(w)
		return
	}
	application, err := s.queries.GetAdoptionApplicationByID(r.Context(), id)
	if err != nil {
		handleDBError(w, err)
		return
	}
	if !s.applicationAccess(r, application, false) {
		writeServiceError(w, ErrForbidden)
		return
	}
	history, err := s.queries.ListApplicationStatusHistory(r.Context(), id)
	if err != nil {
		handleDBError(w, err)
		return
	}
	screening, screeningErr := s.queries.GetLatestApplicationScreening(r.Context(), id)
	conversations, err := s.queries.ListApplicationConversations(r.Context(), id)
	if err != nil {
		handleDBError(w, err)
		return
	}
	// Keep the normal conversation visibility boundary even for future channels.
	visible := make([]database.Conversation, 0, len(conversations))
	for _, conversation := range conversations {
		if allowed, _ := s.conversationAllowed(r, conversation); allowed {
			visible = append(visible, conversation)
		}
	}
	response := applicationDetailResponse{Application: application, History: history, Conversations: visible}
	if screeningErr == nil {
		response.Screening = &screening
	} else if screeningErr != pgx.ErrNoRows {
		handleDBError(w, screeningErr)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) submitScreening(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(r, "applicationId")
	if !ok {
		invalidPath(w)
		return
	}
	actor, _ := subjectUUID(r)
	application, err := s.queries.GetAdoptionApplicationByID(r.Context(), id)
	if err != nil {
		handleDBError(w, err)
		return
	}
	if actor != application.AdopterID {
		writeServiceError(w, ErrForbidden)
		return
	}
	var request screeningRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	errs := fieldErrors{}
	request.Housing = required(errs, "housing", request.Housing, 1000)
	request.Household = required(errs, "household", request.Household, 1000)
	request.Experience = required(errs, "experience", request.Experience, 2000)
	request.CarePlan = required(errs, "care_plan", request.CarePlan, 3000)
	if len(request.CarePlan) < 20 {
		errs.add("care_plan", "must contain at least 20 characters")
	}
	if !errs.empty() {
		writeProblem(w, http.StatusUnprocessableEntity, "Validation failed", "review the invalid fields", errs)
		return
	}
	answers, _ := json.Marshal(request)
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		writeServiceError(w, err)
		return
	}
	defer rollbackTransaction(r.Context(), tx)
	q := database.New(tx)
	if _, err = q.LockAdoptionApplication(r.Context(), id); err != nil {
		handleDBError(w, err)
		return
	}
	application, err = q.GetAdoptionApplicationByID(r.Context(), id)
	if err != nil {
		handleDBError(w, err)
		return
	}
	switch domain.ApplicationStatus(application.Status) {
	case domain.ApplicationPending, domain.ApplicationScreening, domain.ApplicationMoreInfo:
	default:
		writeServiceError(w, ErrConflict)
		return
	}
	// Answers are versioned: editing them (for example after the organization
	// asks for more information) adds a new version instead of rewriting one
	// that was already submitted or reviewed.
	questions := []byte(`["housing","household","experience","care_plan","has_other_animals","accepts_follow_up"]`)
	screening, err := q.GetLatestApplicationScreening(r.Context(), id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		screening, err = q.CreateApplicationScreening(r.Context(), database.CreateApplicationScreeningParams{ApplicationID: id, Version: 1, Questions: questions, RequestedBy: actor})
	case err == nil && screening.Status != "requested":
		screening, err = q.CreateApplicationScreening(r.Context(), database.CreateApplicationScreeningParams{ApplicationID: id, Version: screening.Version + 1, Questions: questions, RequestedBy: actor})
	}
	if err != nil {
		handleDBError(w, err)
		return
	}
	screening, err = q.SubmitApplicationScreening(r.Context(), database.SubmitApplicationScreeningParams{Answers: answers, ID: screening.ID})
	if err != nil {
		handleDBError(w, err)
		return
	}
	if application.Status == string(domain.ApplicationPending) || application.Status == string(domain.ApplicationMoreInfo) {
		// History first: the notification trigger reads the reason from it.
		from, reason := application.Status, "Triagem respondida pelo adotante"
		if _, err = q.AddApplicationStatusHistory(r.Context(), database.AddApplicationStatusHistoryParams{ApplicationID: id, FromStatus: &from, ToStatus: string(domain.ApplicationScreening), Reason: &reason, ChangedBy: actor}); err != nil {
			handleDBError(w, err)
			return
		}
		_, err = q.SetApplicationStatus(r.Context(), database.SetApplicationStatusParams{Status: string(domain.ApplicationScreening), ActorID: actor, ID: id, OrganizationID: application.OrganizationID})
		if err != nil {
			handleDBError(w, err)
			return
		}
	}
	if err = tx.Commit(r.Context()); err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, screening)
}

func (s *Server) decideApplication(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(r, "applicationId")
	if !ok {
		invalidPath(w)
		return
	}
	actor, _ := subjectUUID(r)
	application, err := s.queries.GetAdoptionApplicationByID(r.Context(), id)
	if err != nil {
		handleDBError(w, err)
		return
	}
	if !s.applicationAccess(r, application, true) {
		writeServiceError(w, ErrForbidden)
		return
	}
	var request applicationDecisionRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	to := request.Decision
	if to == "needs_information" {
		to = string(domain.ApplicationMoreInfo)
	}
	if to != string(domain.ApplicationAccepted) && to != string(domain.ApplicationRejected) && to != string(domain.ApplicationMoreInfo) {
		writeProblem(w, http.StatusUnprocessableEntity, "Validation failed", "invalid decision", nil)
		return
	}
	reason := strings.TrimSpace(request.Reason)
	if len(reason) < 5 || len(reason) > 2000 {
		writeProblem(w, http.StatusUnprocessableEntity, "Validation failed", "reason must contain between 5 and 2000 characters", nil)
		return
	}
	if err := domain.ValidateApplicationTransition(domain.ApplicationStatus(application.Status), domain.ApplicationStatus(to)); err != nil {
		writeProblem(w, http.StatusConflict, "Invalid state transition", err.Error(), nil)
		return
	}
	if to == string(domain.ApplicationAccepted) && !s.publicOrganization(r, application.OrganizationID) {
		writeProblem(w, http.StatusConflict, "Organization not verified", "the responsible organization must be verified and active", nil)
		return
	}
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		writeServiceError(w, err)
		return
	}
	defer rollbackTransaction(r.Context(), tx)
	q := database.New(tx)
	// Serialize decisions with withdrawals and validate against the locked state.
	if _, err = database.New(tx).LockAdoptionApplication(r.Context(), id); err != nil {
		handleDBError(w, err)
		return
	}
	application, err = q.GetAdoptionApplicationByID(r.Context(), id)
	if err != nil {
		handleDBError(w, err)
		return
	}
	if err = domain.ValidateApplicationTransition(domain.ApplicationStatus(application.Status), domain.ApplicationStatus(to)); err != nil {
		writeServiceError(w, ErrConflict)
		return
	}
	// History first: the notification trigger reads the reason from it.
	from := application.Status
	if _, err = q.AddApplicationStatusHistory(r.Context(), database.AddApplicationStatusHistoryParams{ApplicationID: id, FromStatus: &from, ToStatus: to, Reason: &reason, ChangedBy: actor}); err != nil {
		handleDBError(w, err)
		return
	}
	updated, err := q.SetApplicationStatus(r.Context(), database.SetApplicationStatusParams{Status: to, Reason: &reason, ActorID: actor, ID: id, OrganizationID: application.OrganizationID})
	if err != nil {
		handleDBError(w, err)
		return
	}
	// The decision and its message also go to the adopter's conversation, so
	// they can answer there; a rejection then closes it.
	posted, err := postDecisionMessage(r, q, id, actor, decisionMessage(to, reason))
	if err != nil {
		handleDBError(w, err)
		return
	}
	if to == string(domain.ApplicationRejected) {
		if err = q.CloseWithdrawnApplicationConversations(r.Context(), database.CloseWithdrawnApplicationConversationsParams{ApplicationID: id, ActorID: actor}); err != nil {
			handleDBError(w, err)
			return
		}
	}
	if to == string(domain.ApplicationAccepted) {
		if _, err = q.SetAnimalStatus(r.Context(), database.SetAnimalStatusParams{Status: string(domain.AnimalInAdoption), Reason: &reason, ID: application.AnimalID, OrganizationID: application.OrganizationID}); err != nil {
			handleDBError(w, err)
			return
		}
	}
	if err = tx.Commit(r.Context()); err != nil {
		writeServiceError(w, err)
		return
	}
	for i := range posted {
		s.chat.publish(posted[i].ConversationID, chatEvent{Type: chatMessageCreated, Message: &posted[i]}, nil)
	}
	writeJSON(w, http.StatusOK, updated)
}

var decisionMessagePrefixes = map[string]string{
	string(domain.ApplicationAccepted): "Pedido de adoção aprovado.",
	string(domain.ApplicationRejected): "Pedido de adoção recusado.",
	string(domain.ApplicationMoreInfo): "Precisamos de mais informações para continuar o pedido. Responda por aqui ou edite a triagem no pedido.",
}

// decisionMessage is the chat message that announces a decision.
func decisionMessage(status, reason string) string {
	return decisionMessagePrefixes[status] + "\n\n" + reason
}

// postDecisionMessage adds body, from the deciding member, to the open
// adopter conversations of an application and returns the stored messages.
func postDecisionMessage(r *http.Request, q *database.Queries, applicationID, actor pgtype.UUID, body string) ([]database.Message, error) {
	conversations, err := q.ListApplicationConversations(r.Context(), applicationID)
	if err != nil {
		return nil, err
	}
	posted := []database.Message{}
	for _, conversation := range conversations {
		if conversation.Kind != string(domain.ConversationAdopter) || conversation.Status != "open" {
			continue
		}
		message, err := q.CreateMessage(r.Context(), database.CreateMessageParams{ConversationID: conversation.ID, SenderID: actor, Body: body})
		if err != nil {
			return nil, err
		}
		posted = append(posted, message)
	}
	return posted, nil
}

func (s *Server) listConversations(w http.ResponseWriter, r *http.Request) {
	actor, _ := subjectUUID(r)
	offset, size, page := pagination(r)
	if rawOrg := strings.TrimSpace(r.URL.Query().Get("organization_id")); rawOrg != "" {
		orgID, ok := pathUUIDValue(rawOrg)
		if !ok {
			invalidPath(w)
			return
		}
		if _, allowed := s.activeMember(r, orgID, actor); !allowed && !hasRole(r, auth.RoleAdmin) {
			writeServiceError(w, ErrForbidden)
			return
		}
		items, err := s.queries.ListOrganizationConversations(r.Context(), database.ListOrganizationConversationsParams{OrganizationID: orgID, PageOffset: offset, PageSize: size})
		if err != nil {
			handleDBError(w, err)
			return
		}
		total, err := s.queries.CountOrganizationConversations(r.Context(), database.CountOrganizationConversationsParams{OrganizationID: orgID})
		if err != nil {
			handleDBError(w, err)
			return
		}
		page.Total = int(total)
		writeJSON(w, http.StatusOK, collectionResponse[database.ListOrganizationConversationsRow]{Items: items, Page: page})
		return
	}
	items, err := s.queries.ListUserConversations(r.Context(), database.ListUserConversationsParams{UserID: actor, PageOffset: offset, PageSize: size})
	if err != nil {
		handleDBError(w, err)
		return
	}
	total, err := s.queries.CountUserConversations(r.Context(), actor)
	if err != nil {
		handleDBError(w, err)
		return
	}
	page.Total = int(total)
	writeJSON(w, http.StatusOK, collectionResponse[database.ListUserConversationsRow]{Items: items, Page: page})
}

func (s *Server) conversationAllowed(r *http.Request, conversation database.Conversation) (bool, bool) {
	actor, ok := subjectUUID(r)
	if !ok {
		return false, false
	}
	if actor == conversation.CounterpartyUserID {
		return true, false
	}
	_, member := s.activeMember(r, conversation.OrganizationID, actor)
	return member || hasRole(r, auth.RoleAdmin), member || hasRole(r, auth.RoleAdmin)
}

func (s *Server) listMessages(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(r, "conversationId")
	if !ok {
		invalidPath(w)
		return
	}
	conversation, err := s.queries.GetConversationByID(r.Context(), id)
	if err != nil {
		handleDBError(w, err)
		return
	}
	allowed, moderator := s.conversationAllowed(r, conversation)
	if !allowed {
		writeServiceError(w, ErrForbidden)
		return
	}
	_, size, page := pagination(r)
	var before pgtype.UUID
	if raw := r.URL.Query().Get("before"); raw != "" {
		var valid bool
		before, valid = pathUUIDValue(raw)
		if !valid {
			invalidPath(w)
			return
		}
	}
	if before.Valid {
		valid, cursorErr := s.queries.IsVisibleMessageCursor(r.Context(), database.IsVisibleMessageCursorParams{ID: before, ConversationID: id, IncludeModerated: moderator})
		if cursorErr != nil {
			handleDBError(w, cursorErr)
			return
		}
		if !valid {
			writeProblem(w, http.StatusUnprocessableEntity, "Validation failed", "before must identify a visible message in this conversation", nil)
			return
		}
	}
	items, err := s.queries.ListMessagesBeforeCursor(r.Context(), database.ListMessagesBeforeCursorParams{ConversationID: id, IncludeModerated: moderator, PageSize: size, BeforeID: before})
	if err != nil {
		handleDBError(w, err)
		return
	}
	total, err := s.queries.CountConversationMessages(r.Context(), database.CountConversationMessagesParams{ConversationID: id, IncludeModerated: moderator})
	if err != nil {
		handleDBError(w, err)
		return
	}
	page.Total = int(total)
	writeJSON(w, http.StatusOK, collectionResponse[database.Message]{Items: items, Page: page})
}

func (s *Server) sendMessage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(r, "conversationId")
	if !ok {
		invalidPath(w)
		return
	}
	moderator, err := s.authorizeMessage(r, id)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	var request messageRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	body, ok := messageBody(request.Body)
	if !ok {
		writeProblem(w, http.StatusUnprocessableEntity, "Validation failed", messageBodyRule, nil)
		return
	}
	response, err := s.postMessage(r, id, body, moderator)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	s.chat.publish(id, chatEvent{Type: chatMessageCreated, Message: &response.Message}, nil)
	writeJSON(w, http.StatusCreated, response)
}

// authorizeMessage reports whether the actor may post to an open conversation
// and whether they see it as an organization moderator.
func (s *Server) authorizeMessage(r *http.Request, conversationID pgtype.UUID) (bool, error) {
	if !s.validAccount(r) {
		return false, ErrForbidden
	}
	conversation, err := s.queries.GetConversationByID(r.Context(), conversationID)
	if err != nil {
		return false, serviceError(err)
	}
	allowed, moderator := s.conversationAllowed(r, conversation)
	if !allowed || conversation.Status != "open" {
		return false, ErrForbidden
	}
	return moderator, nil
}

const messageBodyRule = "body must contain between 1 and 5000 characters"

func messageBody(raw string) (string, bool) {
	body := strings.TrimSpace(raw)
	return body, len(body) >= 1 && len(body) <= 5000
}

// postMessage stores an authorized, validated message and flags content that
// moderation rules consider risky.
func (s *Server) postMessage(r *http.Request, conversationID pgtype.UUID, body string, moderator bool) (messageResponse, error) {
	actor, _ := subjectUUID(r)
	message, err := s.queries.CreateMessage(r.Context(), database.CreateMessageParams{ConversationID: conversationID, SenderID: actor, Body: body})
	if err != nil {
		return messageResponse{}, serviceError(err)
	}
	inspection := moderation.Inspect(body)
	if inspection.Flagged {
		reason := strings.Join(inspection.Reasons, ",")
		message, err = s.queries.ModerateMessage(r.Context(), database.ModerateMessageParams{ModerationStatus: "flagged", ModerationReason: &reason, ModeratedBy: actor, ID: message.ID})
		if err != nil {
			return messageResponse{}, serviceError(err)
		}
	}
	response := messageResponse{Message: message}
	if inspection.Flagged && !moderator {
		response.Warning = "message flagged for organization review"
	}
	return response, nil
}

var _ = pgtype.UUID{}
