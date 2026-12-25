package publicid

import (
	"errors"
	"fmt"
	"math/big"
	"strings"

	"github.com/google/uuid"
)

type Prefix string

const (
	Intent         Prefix = "pi_"
	Session        Prefix = "cs_"
	Link           Prefix = "plink_"
	Attempt        Prefix = "att_"
	Gateway        Prefix = "gw_"
	GatewayRequest Prefix = "greq_"
	Domain         Prefix = "pmd_"
	Account        Prefix = "acct_"
	Org            Prefix = "org_"
	APIKey         Prefix = "key_"
	Event          Prefix = "evt_"
	Endpoint       Prefix = "we_"
	Request        Prefix = "req_"
	encoded               = 22
	alphabet              = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
)

var (
	ErrInvalid = errors.New("invalid id")
	base       = big.NewInt(int64(len(alphabet)))
	limit      = new(big.Int).Lsh(big.NewInt(1), 128)
)

func Encode(p Prefix, id uuid.UUID) string {
	n := new(big.Int).SetBytes(id[:])
	out := make([]byte, encoded)
	digit := new(big.Int)
	for i := encoded - 1; i >= 0; i-- {
		n.DivMod(n, base, digit)
		out[i] = alphabet[digit.Int64()]
	}
	return string(p) + string(out)
}

func Decode(p Prefix, s string) (uuid.UUID, error) {
	body, ok := strings.CutPrefix(s, string(p))
	if !ok {
		return uuid.Nil, fmt.Errorf("%w: %q does not start with %s", ErrInvalid, s, p)
	}
	if len(body) != encoded {
		return uuid.Nil, fmt.Errorf("%w: %q is not %d characters after %s", ErrInvalid, s, encoded, p)
	}
	n := new(big.Int)
	for i := 0; i < len(body); i++ {
		digit := strings.IndexByte(alphabet, body[i])
		if digit < 0 {
			return uuid.Nil, fmt.Errorf("%w: %q has a character outside 0-9, A-Z and a-z", ErrInvalid, s)
		}
		n.Mul(n, base).Add(n, big.NewInt(int64(digit)))
	}
	if n.Cmp(limit) >= 0 {
		return uuid.Nil, fmt.Errorf("%w: %q is too large for an id", ErrInvalid, s)
	}
	var id uuid.UUID
	n.FillBytes(id[:])
	return id, nil
}
