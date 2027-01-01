package payments

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func (d CustomerDetails) without(locked CustomerDetails) CustomerDetails {
	if locked.Name != "" {
		d.Name = ""
	}
	if locked.Phone != "" {
		d.Phone = ""
	}
	if locked.Email != "" {
		d.Email = ""
	}
	return d
}

func TestPhonesAreReadAsTheCustomerMeantThem(t *testing.T) {
	for typed, want := range map[string]string{
		"050-123-4567":       "+966501234567",
		"+966 (50) 123 4567": "+966501234567",
		"٠٥٠١٢٣٤٥٦٧":         "+966501234567",
		"+٩٦٦٥٠١٢٣٤٥٦٧":      "+966501234567",
		"۰۵۰۱۲۳۴۵۶۷":         "+966501234567",
	} {
		cleaned, err := CustomerDetails{Phone: typed}.clean("SAR")
		require.NoError(t, err, typed)
		require.Equal(t, want, cleaned.Phone, typed)
	}
	cleaned, err := CustomerDetails{Phone: "3600 1234"}.clean("BHD")
	require.NoError(t, err)
	require.Equal(t, "+97336001234", cleaned.Phone, "a number without its country code belongs to the country of the currency")
	for _, bad := range []string{"12ab", "+96650123456789012", "05012"} {
		_, err := CustomerDetails{Phone: bad}.clean("SAR")
		var problem *Error
		require.ErrorAs(t, err, &problem, bad)
		require.Equal(t, []string{"customer_details.phone"}, problem.Fields, bad)
	}
	for email, ok := range map[string]bool{"abualbaqa.alrundi@example.com": true, "f.a+1@mail.example.sa": true, "a..b@x.com": false, "a[b@x.com": false, "صالح@example.com": true, "a@مثال.السعودية": true} {
		_, err := CustomerDetails{Email: email}.clean("SAR")
		require.Equal(t, ok, err == nil, email)
	}
}
