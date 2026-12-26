package payments

import (
	"strings"

	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
)

type Requirement string

const (
	RequirementDefault  Requirement = ""
	RequirementOff      Requirement = "off"
	RequirementOptional Requirement = "optional"
	RequirementRequired Requirement = "required"
)

type CustomerFields struct {
	Name  Requirement
	Email Requirement
	Phone Requirement
}

type Ask string

const (
	AskOff      Ask = "off"
	AskOptional Ask = "optional"
	AskRequired Ask = "required"
)

type CustomerForm struct {
	Name         Ask
	Email        Ask
	Phone        Ask
	EmailOrPhone bool
}

func (r Requirement) valid() bool {
	switch r {
	case RequirementDefault, RequirementOff, RequirementOptional, RequirementRequired:
		return true
	}
	return false
}

func (f CustomerFields) clean() (CustomerFields, error) {
	for field, r := range map[string]Requirement{"customer_fields.name": f.Name, "customer_fields.email": f.Email, "customer_fields.phone": f.Phone} {
		if !r.valid() {
			return f, invalid(reason.FieldNotInList, reason.Params{"field": field})
		}
	}
	return f, nil
}

func (r Requirement) ask(otherwise Ask) Ask {
	if r == RequirementDefault {
		return otherwise
	}
	return Ask(r)
}

func (f CustomerFields) Form() CustomerForm {
	form := CustomerForm{Name: f.Name.ask(AskRequired), Email: f.Email.ask(AskOff), Phone: f.Phone.ask(AskOff)}
	if f.Email == RequirementDefault && f.Phone == RequirementDefault {
		form.EmailOrPhone = true
	}
	return form
}

func (f CustomerForm) check(c CustomerDetails) error {
	if f.Name == AskRequired && c.Name == "" {
		return invalidField(reason.CustomerNameRequired, nil, "customer.name")
	}
	if f.EmailOrPhone {
		if c.Email == "" && c.Phone == "" {
			return invalidField(reason.CustomerContactRequired, nil, "customer.email", "customer.phone")
		}
		return nil
	}
	if f.Email == AskRequired && c.Email == "" {
		return invalidField(reason.CustomerEmailRequired, nil, "customer.email")
	}
	if f.Phone == AskRequired && c.Phone == "" {
		return invalidField(reason.CustomerPhoneRequired, nil, "customer.phone")
	}
	return nil
}

func (f CustomerFields) columns() (name, email, phone *store.CustomerField) {
	return f.Name.column(), f.Email.column(), f.Phone.column()
}

func (r Requirement) column() *store.CustomerField {
	if r == RequirementDefault {
		return nil
	}
	c := store.CustomerField(r)
	return &c
}

func requirementOf(c *store.CustomerField) Requirement {
	if c == nil {
		return RequirementDefault
	}
	return Requirement(*c)
}

func fieldsOf(name, email, phone *store.CustomerField) CustomerFields {
	return CustomerFields{Name: requirementOf(name), Email: requirementOf(email), Phone: requirementOf(phone)}
}

func SplitContact(value string) (email, phone string) {
	value = strings.TrimSpace(value)
	if strings.Contains(value, "@") {
		return value, ""
	}
	return "", value
}
