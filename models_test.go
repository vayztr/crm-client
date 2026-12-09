package crmclient

import (
	"encoding/json"
	"strings"
	"testing"
)

// Golden output of json.Marshal on v0.4.3's CustomerPayload (git show v0.4.3:models.go)
// for fullCustomer() and for the zero value.
const (
	goldenFullV043 = `{"email":"a@b.com","id_in_project":"42","name":"Ayşe","surname":"Yılmaz","company_name":"Okul A.Ş.","company_phone":"02120000000","company_id_in_project":"7","birthday":"1990-01-01","phone":"5550000000","country_code":"90","is_sub_user":true,"parent_user_id":"1","special_fields":[{"field":"plan","value":"pro"}],"created_at":"2026-01-01T00:00:00Z","agent_id":3,"agent_code":"AG","campaign_code":"CMP"}`
	goldenZeroV043 = `{"email":"","id_in_project":"","name":"","surname":"","company_name":"","company_phone":"","company_id_in_project":"","birthday":"","phone":"","country_code":"","is_sub_user":null,"parent_user_id":"","special_fields":null,"created_at":"","agent_id":0,"agent_code":"","campaign_code":""}`
)

func fullCustomer() CustomerPayload {
	t := true
	return CustomerPayload{
		Email: "a@b.com", IDInProject: "42", Name: "Ayşe", Surname: "Yılmaz",
		CompanyName: "Okul A.Ş.", CompanyPhone: "02120000000", CompanyID: "7",
		BirthDay: "1990-01-01", Phone: "5550000000", CountryCode: "90",
		IsSubUser: &t, ParentUserID: "1",
		SpecialFields: []SpecialField{{Field: "plan", Value: "pro"}},
		CreatedAt:     "2026-01-01T00:00:00Z", AgentID: 3, AgentCode: "AG", CampaignCode: "CMP",
	}
}

func TestCustomerPayloadMatchesV043(t *testing.T) {
	cases := map[string]struct {
		payload CustomerPayload
		want    string
	}{
		"full": {fullCustomer(), goldenFullV043},
		"zero": {CustomerPayload{}, goldenZeroV043},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := json.Marshal(tc.payload)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.want {
				t.Fatalf("JSON differs from v0.4.3\n got: %s\nwant: %s", got, tc.want)
			}
		})
	}
}

func TestCustomerPayloadNewFields(t *testing.T) {
	isCompany, isActive := false, true
	p := fullCustomer()
	p.Address = "Ankara"
	p.IsCompany = &isCompany
	p.IsActive = &isActive

	got, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.TrimSuffix(goldenFullV043, "}") + `,"address":"Ankara","is_company":false,"is_active":true}`
	if string(got) != want {
		t.Fatalf("\n got: %s\nwant: %s", got, want)
	}
}
