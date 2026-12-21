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
		"050-123-4567":       "0501234567",
		"+966 (50) 123 4567": "+966501234567",
		"٠٥٠١٢٣٤٥٦٧":         "0501234567",
		"+٩٦٦٥٠١٢٣٤٥٦٧":      "+966501234567",
		"۰۵۰۱۲۳۴۵۶۷":         "0501234567",
	} {
		cleaned, err := CustomerDetails{Phone: typed}.clean()
		require.NoError(t, err, typed)
		require.Equal(t, want, cleaned.Phone, typed)
	}
	for _, bad := range []string{"12ab", "+96650123456789012"} {
		_, err := CustomerDetails{Phone: bad}.clean()
		require.Error(t, err, bad)
	}
	for email, ok := range map[string]bool{"faisal@example.com": true, "f.a+1@mail.example.sa": true, "a..b@x.com": false, "a[b@x.com": false, "محمد@example.com": true, "a@مثال.السعودية": true} {
		_, err := CustomerDetails{Email: email}.clean()
		require.Equal(t, ok, err == nil, email)
	}
}
