package api

import (
	"strings"
	"testing"
	"time"
)

func TestFormatBRL(t *testing.T) {
	for cents, want := range map[int64]string{0: "R$ 0,00", 5: "R$ 0,05", 1000: "R$ 10,00", 123456: "R$ 1.234,56", 100000000: "R$ 1.000.000,00"} {
		if got := formatBRL(&cents); got != want {
			t.Errorf("formatBRL(%d) = %q, want %q", cents, got, want)
		}
	}
}

func TestRenderNotification(t *testing.T) {
	reason := "Faltou o comprovante de residência"
	starts := time.Date(2026, 12, 5, 17, 30, 0, 0, time.UTC)
	earlier := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	anonymous := (*string)(nil)
	cents := int64(2500)
	previous := "needs_information"
	cases := []struct {
		name        string
		n           notificationContext
		title, body string
	}{
		{"new application for the organization", notificationContext{Kind: "application", Event: "submitted", Audience: "organization", OrganizationName: "Patas", Data: notificationData{AnimalName: "Rex", AdopterName: "Ana"}},
			"Novo pedido de adoção", "Ana quer adotar Rex."},
		{"rejection with reason for the adopter", notificationContext{Kind: "application", Event: "rejected", Audience: "requester", OrganizationName: "Patas", Data: notificationData{AnimalName: "Rex", Reason: &reason}},
			"Pedido de adoção recusado", "Patas recusou seu pedido para adotar Rex. Motivo: " + reason},
		{"more information requested, organization copy", notificationContext{Kind: "application", Event: "more_information_requested", Audience: "organization", Data: notificationData{AnimalName: "Rex", AdopterName: "Ana", Reason: &reason}},
			"Informações solicitadas", "Foram pedidas mais informações a Ana sobre o pedido para adotar Rex. Mensagem da ONG: " + reason},
		{"surrender needs information, organization copy", notificationContext{Kind: "surrender", Event: "needs_information", Audience: "organization", Data: notificationData{AnimalName: "Rex", RequesterName: "Ana", Reason: &reason}},
			"Informações solicitadas", "Foram pedidas mais informações a Ana sobre a entrega de Rex. Mensagem da ONG: " + reason},
		{"rescheduled appointment in its timezone", notificationContext{Kind: "appointment", Event: "rescheduled", Audience: "requester", Data: notificationData{AnimalName: "Rex", AppointmentKind: "home_visit", StartsAt: &starts, Timezone: "America/Sao_Paulo", LocationName: "Sua casa"}},
			"Agendamento remarcado", "Agendamento de visita domiciliar para a adoção de Rex remarcado para 05/12/2026 às 14:30, em Sua casa."},
		{"rescheduled appointment with its previous time", notificationContext{Kind: "appointment", Event: "rescheduled", Audience: "requester", Data: notificationData{AnimalName: "Rex", AppointmentKind: "interview", StartsAt: &starts, PreviousStartsAt: &earlier, Timezone: "America/Sao_Paulo"}},
			"Agendamento remarcado", "Agendamento de entrevista para a adoção de Rex remarcado de 04/12/2026 às 09:00 para 05/12/2026 às 14:30."},
		{"anonymous donation for the organization", notificationContext{Kind: "donation", Event: "reported", Audience: "organization", Data: notificationData{AmountCents: &cents, DonorName: anonymous}},
			"Nova doação informada", "Doação de R$ 25,00 informada por doador anônimo. Confirme o recebimento."},
		{"resubmitted return", notificationContext{Kind: "surrender", Event: "submitted", Audience: "organization", Data: notificationData{SurrenderKind: "return", AnimalName: "Rex", RequesterName: "Ana", PreviousStatus: &previous}},
			"Informações recebidas", "Ana completou a solicitação de devolução de Rex."},
		{"post excerpt", notificationContext{Kind: "post", Event: "published", Audience: "requester", OrganizationName: "Patas", Data: notificationData{Excerpt: "Feira no sábado"}},
			"Nova publicação de Patas", "Feira no sábado"},
		{"organization verification", notificationContext{Kind: "verification", Event: "approved", Audience: "organization", OrganizationName: "Patas", Data: notificationData{Target: "organization"}},
			"ONG verificada", "Patas foi verificada."},
		{"unknown event keeps a generic title", notificationContext{Kind: "application", Event: "archived", Audience: "requester"},
			"Atualização em um pedido de adoção", ""},
	}
	for _, c := range cases {
		got := renderNotification(c.n)
		if got.Title != c.title || got.Body != c.body {
			t.Errorf("%s: got %q / %q, want %q / %q", c.name, got.Title, got.Body, c.title, c.body)
		}
	}
	// Older rows without a snapshot still read naturally.
	if got := renderNotification(notificationContext{Kind: "followup_due", Event: "due"}); !strings.Contains(got.Body, "o animal adotado") {
		t.Errorf("followup_due fallback body = %q", got.Body)
	}
}
