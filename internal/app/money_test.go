package app

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/leethobbit/open-rescue/internal/store"
)

func moneyIDFrom(t *testing.T, location string) int64 {
	t.Helper()
	n, err := strconv.ParseInt(strings.TrimPrefix(location, "/money/"), 10, 64)
	if err != nil {
		t.Fatalf("not a money URL: %q", location)
	}
	return n
}

func (h *harness) ledger() []store.LedgerEntry {
	h.t.Helper()
	list, err := h.app.store.ListLedger(context.Background(), store.LedgerFilter{})
	if err != nil {
		h.t.Fatal(err)
	}
	return list
}

// The M8 exit check: a donation recorded and its thank-you letter printed.
func TestDonationAndThankYouLetter(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()
	today := time.Now().AddDate(0, 0, -1).Format("2006-01-02")

	expect(t, h.post(admin, "/settings/money", url.Values{"tax_id": {"12-3456789"}, "letter_signer": {"Dana Admin, Director"},
		"letter_template": {store.DefaultLetterTemplate}}), http.StatusSeeOther, "/settings/money")
	expect(t, h.post(admin, "/settings/paperwork", url.Values{"org_address": {"12 Gecko Lane\nAkron, OH 44301"},
		"adoption_template": {store.DefaultAdoptionTemplate}}), http.StatusSeeOther, "/settings/paperwork")
	h.post(admin, "/people/new", url.Values{"first_name": {"Riley"}, "last_name": {"Park"}, "address": {"9 Elm St"},
		"city": {"Kent"}, "region": {"OH"}, "postal_code": {"44240"}, "active": {"1"}})
	riley := h.personByName("Riley")

	r := h.post(admin, "/money/new", url.Values{"kind": {"donation"}, "date": {today}, "amount": {"$300"}, "method": {"check"},
		"reference": {"1042"}, "person_id": {id(riley.ID)}})
	expect(t, r, http.StatusSeeOther, "")
	gift := moneyIDFrom(t, r.location)
	if !h.personByName("Riley").HasTag("donor") {
		t.Error("a donor should be tagged as one")
	}
	if m := h.get(admin, "/money"); !strings.Contains(m.body, "Thank-you letters to send") || !strings.Contains(m.body, "Riley Park") {
		t.Error("a $300 gift should be on the letters-to-send list")
	}

	letter := h.get(admin, "/money/"+id(gift)+"/letter")
	expect(t, letter, http.StatusOK, "")
	for _, want := range []string{"Dear Riley Park,", "gift of $300.00", "12-3456789", "Dana Admin, Director", "12 Gecko Lane",
		"9 Elm St", "Kent, OH 44240", "No goods or services", "data-print"} {
		if !strings.Contains(letter.body, want) {
			t.Errorf("letter missing %q", want)
		}
	}
	if strings.Contains(letter.body, "{donor}") || strings.Contains(letter.body, "Before you print") {
		t.Error("letter has unfilled tokens or warnings")
	}

	expect(t, h.post(admin, "/money/"+id(gift)+"/acknowledge", url.Values{"sent": {"1"}}), http.StatusSeeOther, "/money/"+id(gift))
	if m := h.get(admin, "/money"); strings.Contains(m.body, "Thank-you letters to send") {
		t.Error("a sent letter should leave the list")
	}

	// An anonymous in-kind gift: described, not valued, in the letter.
	r = h.post(admin, "/money/new", url.Values{"kind": {"donation"}, "date": {today}, "method": {"in_kind"},
		"amount": {"80"}, "in_kind": {"Two bags of cypress mulch"}})
	expect(t, r, http.StatusSeeOther, "")
	l2 := h.get(admin, "/money/"+id(moneyIDFrom(t, r.location))+"/letter")
	if !strings.Contains(l2.body, "Dear Friend,") || !strings.Contains(l2.body, "the following items: Two bags of cypress mulch") ||
		strings.Contains(l2.body, "$80.00") {
		t.Error("in-kind letter should describe the items without valuing them")
	}

	// Riley's page shows the giving.
	if p := h.get(admin, "/people/"+id(riley.ID)); !strings.Contains(p.body, "$300.00") {
		t.Error("person page should show their donation")
	}
}

func TestMoneyRulesExpensesAndTotals(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()
	day := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	future := time.Now().AddDate(0, 0, 3).Format("2006-01-02")
	cats, _ := h.app.store.Categories(context.Background(), false)
	vet := cats[0]

	bad := []url.Values{
		{"kind": {"expense"}, "date": {day}, "amount": {"40"}, "method": {"card"}},                                 // no category
		{"kind": {"expense"}, "date": {day}, "amount": {"40"}, "method": {"in_kind"}, "category_id": {id(vet.ID)}}, // in-kind expense
		{"kind": {"donation"}, "date": {day}, "amount": {"0"}, "method": {"cash"}},                                 // zero
		{"kind": {"donation"}, "date": {future}, "amount": {"10"}, "method": {"cash"}},                             // future
		{"kind": {"donation"}, "date": {day}, "method": {"in_kind"}},                                               // no description
		{"kind": {"donation"}, "date": {day}, "amount": {"10.555"}, "method": {"cash"}},                            // bad amount
	}
	for i, v := range bad {
		if r := h.post(admin, "/money/new", v); r.status != http.StatusUnprocessableEntity {
			t.Errorf("case %d: status %d, want 422", i, r.status)
		}
	}
	if n := len(h.ledger()); n != 0 {
		t.Fatalf("refused forms recorded %d entries", n)
	}

	an := h.addAnimal("Biscuit", "medical_hold")
	r := h.post(admin, "/money/new", url.Values{"kind": {"expense"}, "date": {day}, "amount": {"120.50"}, "method": {"card"},
		"category_id": {id(vet.ID)}, "payee": {"Exotics Vet Clinic"}, "animal_id": {id(an)}})
	expect(t, r, http.StatusSeeOther, "")
	h.post(admin, "/money/new", url.Values{"kind": {"grant"}, "date": {day}, "amount": {"500"}, "method": {"online"},
		"person_id_new_org": {"Herp Society"}})
	m := h.get(admin, "/money?month="+day)
	for _, want := range []string{"$500.00", "$120.50", "$379.50", "Exotics Vet Clinic", "Vet care", "Herp Society"} {
		if !strings.Contains(m.body, want) {
			t.Errorf("money page missing %q", want)
		}
	}
	if m := h.get(admin, "/money?month="+day+"&dir=out"); strings.Contains(m.body, "Herp Society") {
		t.Error("money-out filter showed income")
	}

	// Edit the expense, then delete it.
	exp := moneyIDFrom(t, r.location)
	expect(t, h.post(admin, "/money/"+id(exp)+"/edit", url.Values{"kind": {"expense"}, "date": {day}, "amount": {"99"},
		"method": {"card"}, "category_id": {id(vet.ID)}}), http.StatusSeeOther, "/money/"+id(exp))
	if e, _ := h.app.store.LedgerByID(context.Background(), exp); e.AmountCents != 9900 || e.AnimalID != 0 {
		t.Errorf("edit not saved: %+v", e)
	}
	expect(t, h.post(admin, "/money/"+id(exp)+"/delete", url.Values{}), http.StatusSeeOther, "")
	if n := len(h.ledger()); n != 1 {
		t.Errorf("after delete: %d entries", n)
	}

	// Categories: add, refuse a duplicate, retire.
	expect(t, h.post(admin, "/settings/categories", url.Values{"name": {"Transport"}}), http.StatusSeeOther, "")
	h.post(admin, "/settings/categories", url.Values{"name": {"transport"}})
	all, _ := h.app.store.Categories(context.Background(), true)
	if len(all) != 7 {
		t.Errorf("categories = %d, want 7 (duplicate refused)", len(all))
	}
	h.post(admin, "/settings/categories/"+id(vet.ID), url.Values{"name": {"Vet care"}})
	if active, _ := h.app.store.Categories(context.Background(), false); len(active) != 6 {
		t.Errorf("active categories = %d, want 6 after retiring one", len(active))
	}

	// Volunteers can't see money.
	vol := h.inviteAs(admin, "vol@example.org", store.RoleVolunteer)
	expect(t, h.get(vol, "/money"), http.StatusForbidden, "")
	if r := h.get(vol, "/"); strings.Contains(r.body, `href="/money"`) || strings.Contains(r.body, `href="/settings"`) {
		t.Error("volunteer nav should show neither Money nor Settings")
	}
	if r := h.get(admin, "/"); !strings.Contains(r.body, `aria-label="Settings"`) || strings.Contains(r.body, `class="tab" href="/settings"`) {
		t.Error("admins reach Settings from the top bar, not a tab")
	}
}

func TestAdoptionFeeGoesInTheLedger(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()
	an := h.addAnimal("Pretzel", "available")
	yesterday := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	expect(t, h.post(admin, "/animals/"+id(an)+"/outcome", url.Values{"outcome": {"adopted"}, "date": {yesterday}, "fee": {"75"},
		"method": {"card"}, "person_id_new_first": {"Jamie"}}), http.StatusSeeOther, "")
	l := h.ledger()
	if len(l) != 1 || l[0].Kind != "adoption_fee" || l[0].AmountCents != 7500 || l[0].Method != "card" ||
		l[0].AnimalID != an || l[0].PersonName != "Jamie" {
		t.Fatalf("adoption fee not in the ledger: %+v", l)
	}
}
