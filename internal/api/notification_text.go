package api

import (
	"strconv"
	"strings"
	"time"
)

// notificationData is the snapshot database triggers store with each
// notification; every field is optional so older rows still render.
type notificationData struct {
	AnimalName       string     `json:"animal_name"`
	AdopterName      string     `json:"adopter_name"`
	RequesterName    string     `json:"requester_name"`
	DonorName        *string    `json:"donor_name"`
	Reason           *string    `json:"reason"`
	PreviousStatus   *string    `json:"previous_status"`
	AmountCents      *int64     `json:"amount_cents"`
	AppointmentKind  string     `json:"appointment_kind"`
	StartsAt         *time.Time `json:"starts_at"`
	PreviousStartsAt *time.Time `json:"previous_starts_at"`
	Timezone         string     `json:"timezone"`
	LocationName     string     `json:"location_name"`
	DueAt            *time.Time `json:"due_at"`
	SurrenderKind    string     `json:"surrender_kind"`
	Excerpt          string     `json:"excerpt"`
	Target           string     `json:"target"`
}

// notificationText is a notification's rendered title and body.
type notificationText struct{ Title, Body string }

// notificationContext is what a notification is rendered from.
type notificationContext struct {
	Kind, Event, Audience string
	OrganizationName      string
	Data                  notificationData
}

var appointmentKindLabels = map[string]string{
	"interview":      "entrevista",
	"home_visit":     "visita domiciliar",
	"meet_and_greet": "encontro com o animal",
	"delivery":       "entrega do animal",
	"follow_up":      "visita de acompanhamento",
}

// Fallback titles for events this renderer does not know yet.
var notificationKindTitles = map[string]string{
	"application":       "Atualização em um pedido de adoção",
	"post":              "Nova publicação",
	"appointment":       "Atualização em um agendamento",
	"surrender":         "Atualização em uma solicitação de entrega",
	"donation":          "Atualização em uma doação",
	"followup":          "Atualização no acompanhamento pós-adoção",
	"followup_due":      "Relato de acompanhamento pendente",
	"verification":      "Atualização na verificação",
	"follower":          "Novo seguidor",
	"animal_submission": "Animal encaminhado para análise",
}

// defaultTimezone formats dates that carry no timezone of their own.
var defaultTimezone = loadLocation("America/Sao_Paulo")

func loadLocation(name string) *time.Location {
	if location, err := time.LoadLocation(name); err == nil {
		return location
	}
	return time.FixedZone("BRT", -3*60*60)
}

func orDefault(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

// withNote appends a reviewer's note, such as a rejection reason, to body.
func withNote(body, label string, note *string) string {
	if note == nil || strings.TrimSpace(*note) == "" {
		return body
	}
	return body + " " + label + ": " + strings.TrimSpace(*note)
}

func formatDay(value *time.Time) string {
	if value == nil {
		return "a data combinada"
	}
	return value.In(defaultTimezone).Format("02/01/2006")
}

func formatMoment(value *time.Time, timezone string) string {
	if value == nil {
		return "horário a combinar"
	}
	location := defaultTimezone
	if timezone != "" {
		location = loadLocation(timezone)
	}
	return value.In(location).Format("02/01/2006 às 15:04")
}

// formatBRL formats cents as Brazilian reais, e.g. "R$ 1.234,56".
func formatBRL(cents *int64) string {
	if cents == nil {
		return "valor não informado"
	}
	value := *cents
	sign := ""
	if value < 0 {
		sign, value = "-", -value
	}
	whole := strconv.FormatInt(value/100, 10)
	var grouped strings.Builder
	for i, digit := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			grouped.WriteByte('.')
		}
		grouped.WriteRune(digit)
	}
	return sign + "R$ " + grouped.String() + "," + strconv.FormatInt(value%100+100, 10)[1:]
}

// renderNotification writes the pt-BR title and body for one notification.
// The title says what happened; the body adds who, which animal and when.
func renderNotification(n notificationContext) notificationText {
	var text notificationText
	switch n.Kind {
	case "application":
		text = renderApplication(n)
	case "appointment":
		text = renderAppointment(n)
	case "followup":
		text = renderFollowup(n)
	case "followup_due":
		d := n.Data
		text = notificationText{"Relato de acompanhamento pendente", "O prazo para enviar o relato sobre " + orDefault(d.AnimalName, "o animal adotado") + " a " + orDefault(n.OrganizationName, "a ONG") + " era " + formatDay(d.DueAt) + "."}
	case "donation":
		text = renderDonation(n)
	case "surrender":
		text = renderSurrender(n)
	case "post":
		org := orDefault(n.OrganizationName, "uma ONG que você segue")
		text = notificationText{"Nova publicação de " + org, orDefault(n.Data.Excerpt, "Veja a nova publicação.")}
	case "verification":
		text = renderVerification(n)
	case "follower":
		text = notificationText{"Novo seguidor", orDefault(n.Data.RequesterName, "Uma pessoa") + " começou a seguir " + orDefault(n.OrganizationName, "a ONG") + "."}
	case "animal_submission":
		text = notificationText{"Animal encaminhado para análise", orDefault(n.Data.RequesterName, "Uma pessoa") + " encaminhou " + orDefault(n.Data.AnimalName, "um animal") + " para " + orDefault(n.OrganizationName, "a ONG") + " avaliar."}
	}
	if text.Title == "" {
		text.Title = orDefault(notificationKindTitles[n.Kind], "Nova notificação")
	}
	return text
}

func renderApplication(n notificationContext) notificationText {
	d, org := n.Data, orDefault(n.OrganizationName, "a ONG")
	animal, adopter := orDefault(d.AnimalName, "o animal"), orDefault(d.AdopterName, "Uma pessoa")
	if n.Audience == "organization" {
		switch n.Event {
		case "submitted":
			return notificationText{"Novo pedido de adoção", adopter + " quer adotar " + animal + "."}
		case "screening":
			if d.PreviousStatus != nil && *d.PreviousStatus == "more_information_requested" {
				return notificationText{"Informações recebidas", adopter + " respondeu às informações pedidas sobre o pedido para adotar " + animal + "."}
			}
			return notificationText{"Pedido em análise", "O pedido de " + adopter + " para adotar " + animal + " está em análise."}
		case "more_information_requested":
			return notificationText{"Informações solicitadas", withNote("Foram pedidas mais informações a "+adopter+" sobre o pedido para adotar "+animal+".", "Mensagem da ONG", d.Reason)}
		case "approved":
			return notificationText{"Pedido aprovado", "O pedido de " + adopter + " para adotar " + animal + " foi aprovado."}
		case "rejected":
			return notificationText{"Pedido recusado", "O pedido de " + adopter + " para adotar " + animal + " foi recusado."}
		case "withdrawn":
			return notificationText{"Pedido retirado", adopter + " retirou o pedido para adotar " + animal + "."}
		case "completed":
			return notificationText{"Adoção concluída", "A adoção de " + animal + " por " + adopter + " foi concluída."}
		case "cancelled":
			return notificationText{"Pedido cancelado", "O pedido de " + adopter + " para adotar " + animal + " foi cancelado."}
		}
		return notificationText{}
	}
	switch n.Event {
	case "submitted":
		return notificationText{"Pedido de adoção enviado", "Seu pedido para adotar " + animal + " foi enviado para " + org + "."}
	case "screening":
		return notificationText{"Pedido em análise", org + " começou a analisar seu pedido para adotar " + animal + "."}
	case "more_information_requested":
		return notificationText{org + " pediu mais informações", withNote("Responda para continuar o pedido de adoção de "+animal+".", "Mensagem da ONG", d.Reason)}
	case "approved":
		return notificationText{"Pedido de adoção aprovado", withNote(org+" aprovou seu pedido para adotar "+animal+".", "Mensagem da ONG", d.Reason)}
	case "rejected":
		return notificationText{"Pedido de adoção recusado", withNote(org+" recusou seu pedido para adotar "+animal+".", "Motivo", d.Reason)}
	case "withdrawn":
		return notificationText{"Pedido de adoção retirado", "Você retirou seu pedido para adotar " + animal + "."}
	case "completed":
		return notificationText{"Adoção concluída", "A adoção de " + animal + " com " + org + " foi concluída. Parabéns!"}
	case "cancelled":
		return notificationText{"Pedido de adoção cancelado", withNote("O pedido para adotar "+animal+" foi cancelado.", "Motivo", d.Reason)}
	}
	return notificationText{}
}

func renderAppointment(n notificationContext) notificationText {
	d := n.Data
	what := "Agendamento de " + orDefault(appointmentKindLabels[d.AppointmentKind], "visita")
	about := " para a adoção de " + orDefault(d.AnimalName, "o animal")
	if n.Audience == "organization" && d.AdopterName != "" {
		about += " com " + d.AdopterName
	}
	when := formatMoment(d.StartsAt, d.Timezone)
	where := ""
	if d.LocationName != "" {
		where = ", em " + d.LocationName
	}
	switch n.Event {
	case "proposed":
		return notificationText{"Novo agendamento proposto", what + about + ": " + when + where + "."}
	case "scheduled":
		return notificationText{"Agendamento confirmado", what + about + ": " + when + where + "."}
	case "rescheduled":
		moved := " remarcado para "
		if d.PreviousStartsAt != nil {
			moved = " remarcado de " + formatMoment(d.PreviousStartsAt, d.Timezone) + " para "
		}
		return notificationText{"Agendamento remarcado", what + about + moved + when + where + "."}
	case "completed":
		return notificationText{"Agendamento concluído", what + about + " de " + when + " foi concluído."}
	case "cancelled":
		return notificationText{"Agendamento cancelado", withNote(what+about+" de "+when+" foi cancelado.", "Motivo", d.Reason)}
	case "no_show":
		return notificationText{"Ausência registrada", what + about + " de " + when + " foi marcado como não comparecimento."}
	}
	return notificationText{}
}

func renderFollowup(n notificationContext) notificationText {
	d, org := n.Data, orDefault(n.OrganizationName, "a ONG")
	animal, adopter := orDefault(d.AnimalName, "o animal adotado"), orDefault(d.AdopterName, "o adotante")
	if n.Audience == "organization" {
		switch n.Event {
		case "scheduled":
			return notificationText{"Acompanhamento agendado", "Relato de " + adopter + " sobre " + animal + " previsto até " + formatDay(d.DueAt) + "."}
		case "submitted":
			return notificationText{"Novo relato de acompanhamento", adopter + " enviou um relato sobre " + animal + "."}
		case "changes_requested":
			return notificationText{"Ajustes solicitados", "Foram pedidos ajustes no relato de " + adopter + " sobre " + animal + "."}
		case "closed":
			return notificationText{"Acompanhamento concluído", "O acompanhamento de " + animal + " com " + adopter + " foi concluído."}
		case "cancelled":
			return notificationText{"Acompanhamento cancelado", "O relato de " + adopter + " sobre " + animal + " foi cancelado."}
		}
		return notificationText{}
	}
	switch n.Event {
	case "scheduled":
		return notificationText{"Acompanhamento agendado", org + " pediu um relato sobre " + animal + " até " + formatDay(d.DueAt) + "."}
	case "submitted":
		return notificationText{"Relato enviado", "Seu relato sobre " + animal + " foi enviado para " + org + "."}
	case "changes_requested":
		return notificationText{"Relato precisa de ajustes", org + " pediu ajustes no seu relato sobre " + animal + "."}
	case "closed":
		return notificationText{"Acompanhamento concluído", org + " concluiu o acompanhamento de " + animal + "."}
	case "cancelled":
		return notificationText{"Acompanhamento cancelado", withNote(org+" cancelou o relato sobre "+animal+".", "Motivo", d.Reason)}
	}
	return notificationText{}
}

func renderDonation(n notificationContext) notificationText {
	d, org, amount := n.Data, orDefault(n.OrganizationName, "a ONG"), formatBRL(n.Data.AmountCents)
	if n.Audience == "organization" {
		donor := "doador anônimo"
		if d.DonorName != nil && *d.DonorName != "" {
			donor = *d.DonorName
		}
		switch n.Event {
		case "reported":
			return notificationText{"Nova doação informada", "Doação de " + amount + " informada por " + donor + ". Confirme o recebimento."}
		case "confirmed":
			return notificationText{"Doação confirmada", "A doação de " + amount + " de " + donor + " foi confirmada."}
		case "not_found":
			return notificationText{"Doação não localizada", "A doação de " + amount + " de " + donor + " foi marcada como não localizada."}
		}
		return notificationText{}
	}
	switch n.Event {
	case "reported":
		return notificationText{"Doação registrada", "Sua doação de " + amount + " para " + org + " foi registrada e aguarda confirmação."}
	case "confirmed":
		return notificationText{"Doação confirmada", org + " confirmou o recebimento da sua doação de " + amount + ". Obrigado!"}
	case "not_found":
		return notificationText{"Doação não localizada", withNote(org+" não localizou sua transferência de "+amount+".", "Motivo", d.Reason)}
	}
	return notificationText{}
}

func renderSurrender(n notificationContext) notificationText {
	d, org := n.Data, orDefault(n.OrganizationName, "a ONG")
	animal, requester := orDefault(d.AnimalName, "o animal"), orDefault(d.RequesterName, "Uma pessoa")
	kind, verb := "entrega", "entregar"
	if d.SurrenderKind == "return" {
		kind, verb = "devolução", "devolver"
	}
	resubmitted := d.PreviousStatus != nil && *d.PreviousStatus == "needs_information"
	if n.Audience == "organization" {
		switch n.Event {
		case "submitted":
			if resubmitted {
				return notificationText{"Informações recebidas", requester + " completou a solicitação de " + kind + " de " + animal + "."}
			}
			return notificationText{"Nova solicitação de " + kind, requester + " quer " + verb + " " + animal + "."}
		case "needs_information":
			return notificationText{"Informações solicitadas", withNote("Foram pedidas mais informações a "+requester+" sobre a "+kind+" de "+animal+".", "Mensagem da ONG", d.Reason)}
		case "accepted":
			return notificationText{"Solicitação aceita", "A " + kind + " de " + animal + " por " + requester + " foi aceita."}
		case "rejected":
			return notificationText{"Solicitação recusada", "A " + kind + " de " + animal + " por " + requester + " foi recusada."}
		case "cancelled":
			return notificationText{"Solicitação cancelada", "A solicitação de " + kind + " de " + animal + " por " + requester + " foi cancelada."}
		case "completed":
			return notificationText{strings.ToUpper(kind[:1]) + kind[1:] + " concluída", "A " + kind + " de " + animal + " por " + requester + " foi concluída."}
		}
		return notificationText{}
	}
	switch n.Event {
	case "submitted":
		if resubmitted {
			return notificationText{"Informações enviadas", "Você completou a solicitação de " + kind + " de " + animal + " para " + org + "."}
		}
		return notificationText{"Solicitação de " + kind + " enviada", "Sua solicitação de " + kind + " de " + animal + " foi enviada para " + org + "."}
	case "needs_information":
		return notificationText{org + " pediu mais informações", withNote("Complete sua solicitação de "+kind+" de "+animal+".", "Mensagem da ONG", d.Reason)}
	case "accepted":
		return notificationText{"Solicitação aceita", withNote(org+" aceitou a "+kind+" de "+animal+".", "Mensagem da ONG", d.Reason)}
	case "rejected":
		return notificationText{"Solicitação recusada", withNote(org+" recusou a "+kind+" de "+animal+".", "Motivo", d.Reason)}
	case "cancelled":
		return notificationText{"Solicitação cancelada", "A solicitação de " + kind + " de " + animal + " foi cancelada."}
	case "completed":
		return notificationText{strings.ToUpper(kind[:1]) + kind[1:] + " concluída", "A " + kind + " de " + animal + " para " + org + " foi concluída."}
	}
	return notificationText{}
}

func renderVerification(n notificationContext) notificationText {
	d := n.Data
	if d.Target == "organization" {
		org := orDefault(n.OrganizationName, "sua ONG")
		switch n.Event {
		case "under_review":
			return notificationText{"Verificação da ONG em análise", "Os documentos de " + org + " estão sendo analisados."}
		case "approved":
			return notificationText{"ONG verificada", withNote(org+" foi verificada.", "Parecer", d.Reason)}
		case "rejected":
			return notificationText{"Verificação da ONG recusada", withNote("A verificação de "+org+" foi recusada.", "Motivo", d.Reason)}
		}
		return notificationText{}
	}
	switch n.Event {
	case "under_review":
		return notificationText{"Verificação em análise", "Seus documentos estão sendo analisados."}
	case "approved":
		return notificationText{"Identidade verificada", withNote("Sua verificação foi aprovada.", "Parecer", d.Reason)}
	case "rejected":
		return notificationText{"Verificação recusada", withNote("Sua verificação foi recusada.", "Motivo", d.Reason)}
	}
	return notificationText{}
}
