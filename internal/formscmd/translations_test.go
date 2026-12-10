package formscmd

import (
	"strings"
	"testing"
)

// Tests for #31 (haij#2568): form and field texts in every language.

const formDetailWithTexts = `{"data":{"id":"form1","title":"Contact us","description":"Write to us","status":"published",` +
	`"display_mode":"all_on_page","save_progress_on_device":false,"locales":["en","sv"],` +
	`"translations":{"en":{"title":"Contact us","description":"Write to us","submit_button_label":"Send"},"sv":{"title":"Kontakta oss","submit_button_label":"Skicka"}},` +
	`"fields":[{"id":"f1","type":"short_text","label":"Name","placeholder":"Ada","hint":null,"required":true,"position":1,"config":{},` +
	`"translations":{"en":{"label":"Name","placeholder":"Ada"},"sv":{"label":"Namn"}}}]}}`

func TestFormsUpdateTextsInALocale(t *testing.T) {
	srv, seen := fieldsServer(t, 200, formDetailWithTexts)
	configHome(t)
	writeProfile(t, srv.URL, "test-token")

	if exit, _, errOut := runForms(t, srv, "update", "form1", "--locale", "sv", "--title", "Kontakta oss",
		"--submit-button-label=Skicka", "--success-message", ""); exit != 0 {
		t.Fatalf("exit=%d stderr=%s", exit, errOut)
	}
	f := seen()[0].Body["form"]
	if f["locale"] != "sv" || f["title"] != "Kontakta oss" || f["submit_button_label"] != "Skicka" {
		t.Errorf("body = %v", f)
	}
	if v, sent := f["success_message"]; !sent || v != "" {
		t.Errorf(`--success-message "" must be sent (it removes sv's text): %v`, f)
	}
	for _, key := range []string{"description", "display_mode", "next_button_label"} {
		if _, sent := f[key]; sent {
			t.Errorf("%s sent although not given: %v", key, f)
		}
	}

	// No --locale: no locale key, so haij writes in the reading language.
	runForms(t, srv, "update", "form1", "--next-button-label", "Next")
	if _, sent := seen()[1].Body["form"]["locale"]; sent {
		t.Errorf("locale sent although not given: %v", seen()[1].Body)
	}

	n := len(seen())
	for _, tc := range []struct {
		args []string
		code string
	}{
		{[]string{"update", "form1", "--locale", "sv"}, "nothing_to_update"},
		{[]string{"update", "form1", "--locale", "", "--title", "x"}, "validation_failed"},
	} {
		exit, out, _ := runForms(t, srv, append(tc.args, "--json")...)
		if exit != 2 || !strings.Contains(out, `"`+tc.code+`"`) {
			t.Errorf("%v: exit=%d out=%s", tc.args, exit, out)
		}
	}
	if len(seen()) != n {
		t.Errorf("a refused update reached the server")
	}
}

// TestFormsGetShowsTexts: get prints the languages and every language's
// own texts; --json keeps them, and the form's fields, as sent (the
// fields were dropped before #31).
func TestFormsGetShowsTexts(t *testing.T) {
	srv, _ := fieldsServer(t, 200, formDetailWithTexts)
	configHome(t)
	writeProfile(t, srv.URL, "test-token")

	exit, out, _ := runForms(t, srv, "get", "form1")
	if exit != 0 {
		t.Fatalf("exit=%d", exit)
	}
	for _, want := range []string{
		"locales:      en, sv\n",
		"texts:\n  en  title: Contact us\n      description: Write to us\n      submit_button_label: Send\n  sv  title: Kontakta oss\n      submit_button_label: Skicka\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("get output lacks %q:\n%s", want, out)
		}
	}

	_, out, _ = runForms(t, srv, "get", "form1", "--json")
	for _, want := range []string{`"locales":["en","sv"]`, `"sv":{"submit_button_label":"Skicka","title":"Kontakta oss"}`, `"fields":[{"id":"f1"`, `"placeholder":"Ada"`, `"hint":null`} {
		if !strings.Contains(out, want) {
			t.Errorf("get --json lacks %s:\n%s", want, out)
		}
	}
}

func TestFormsFieldsTextsInALocale(t *testing.T) {
	srv, seen := fieldsServer(t, 200, `{"data":{"id":"f1","type":"dropdown","label":"Size","placeholder":null,"hint":"Pick one","required":false,"position":1,"config":{},"translations":{"en":{"label":"Size","hint":"Pick one"},"de":{"label":"Größe"}}}}`)
	configHome(t)
	writeProfile(t, srv.URL, "test-token")

	exit, out, errOut := runForms(t, srv, "fields", "update", "f1", "--form-id", "form1", "--locale", "de",
		"--prompt", "Bitte wählen", "--hint", "", "--alt-text=x", "--privacy-policy-label=p", "--body-html=<p>b</p>")
	if exit != 0 {
		t.Fatalf("exit=%d stderr=%s", exit, errOut)
	}
	b := seen()[0].Body["field"]
	if b["locale"] != "de" || b["prompt"] != "Bitte wählen" || b["alt_text"] != "x" || b["privacy_policy_label"] != "p" || b["body_html"] != "<p>b</p>" {
		t.Errorf("body = %v", b)
	}
	if v, sent := b["hint"]; !sent || v != "" {
		t.Errorf(`--hint "" must be sent (it removes de's hint): %v`, b)
	}
	if !strings.Contains(out, "hint:        Pick one\n") || !strings.Contains(out, "texts:\n  de  label: Größe\n  en  label: Size\n      hint: Pick one\n") {
		t.Errorf("field output:\n%s", out)
	}

	// A text alone is something to update; a blank --locale is refused.
	if exit, _, errOut := runForms(t, srv, "fields", "update", "f1", "--form-id", "form1", "--prompt", "Choose"); exit != 0 {
		t.Errorf("text alone: exit=%d stderr=%s", exit, errOut)
	}
	n := len(seen())
	exit, out, _ = runForms(t, srv, "fields", "update", "f1", "--form-id", "form1", "--locale=", "--label", "x", "--json")
	if exit != 2 || !strings.Contains(out, "--locale needs") || len(seen()) != n {
		t.Errorf("blank locale: exit=%d out=%s", exit, out)
	}

	// add takes --locale too.
	runForms(t, srv, "fields", "add", "--form-id", "form1", "--type", "short_text", "--label", "Namn", "--locale", "sv")
	if a := seen()[len(seen())-1].Body["field"]; a["locale"] != "sv" || a["label"] != "Namn" {
		t.Errorf("add body = %v", a)
	}
}

// TestFormsFieldsListLocale: the table shows label, placeholder and hint;
// with --locale, the ones stored in that language, "-" where it has none.
func TestFormsFieldsListLocale(t *testing.T) {
	srv, _ := fieldsServer(t, 200, `{"data":[{"id":"f1","type":"short_text","label":"Name","placeholder":"Ada","hint":null,"required":true,"position":1,"config":{},`+
		`"translations":{"en":{"label":"Name","placeholder":"Ada"},"sv":{"label":"Namn"}}}]}`)
	configHome(t)
	writeProfile(t, srv.URL, "test-token")

	_, out, _ := runForms(t, srv, "fields", "list", "--form-id", "form1")
	if !strings.Contains(out, "PLACEHOLDER") || !strings.Contains(out, "Name   Ada") {
		t.Errorf("list:\n%s", out)
	}
	_, out, _ = runForms(t, srv, "fields", "list", "--form-id", "form1", "--locale", "sv")
	row := strings.Fields(strings.Split(strings.TrimSpace(out), "\n")[1])
	if strings.Join(row[3:6], " ") != "Namn - -" {
		t.Errorf("--locale sv row = %v\n%s", row, out)
	}
	_, out, _ = runForms(t, srv, "fields", "list", "--form-id", "form1", "--json")
	if !strings.Contains(out, `"translations":{"en":{"label":"Name","placeholder":"Ada"},"sv":{"label":"Namn"}}`) {
		t.Errorf("list --json:\n%s", out)
	}
}
