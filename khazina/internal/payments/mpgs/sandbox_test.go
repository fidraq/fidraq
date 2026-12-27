//go:build sandbox

package mpgs_test

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	mpgsclient "github.com/fidraq/fidraq/khazina/internal/clients/mpgs"
	"github.com/fidraq/fidraq/khazina/internal/clients/mpgs/mpgstest"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	adapter "github.com/fidraq/fidraq/khazina/internal/payments/mpgs"
)

var record = flag.Bool("record", false, "save the sandbox answers as the fixtures the replay tests read")

type recording struct {
	mu      sync.Mutex
	answers []recordedAnswer
}

func (r *recording) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	r.answers = append(r.answers, recordedAnswer{Method: req.Method, Path: merchantPath(req.URL.Path), Status: resp.StatusCode, Body: body})
	r.mu.Unlock()
	resp.Body = io.NopCloser(bytes.NewReader(body))
	return resp, nil
}

func scrubber(merchantID string) func([]byte) []byte {
	digits := regexp.MustCompile(`[0-9]{6,}`).FindString(merchantID)
	return func(b []byte) []byte {
		b = adapter.Redaction.ResponseBody(b)
		b = bytes.ReplaceAll(b, []byte(merchantID), []byte("TESTMERCHANT"))
		b = bytes.ReplaceAll(b, []byte(strings.TrimPrefix(merchantID, "TEST")), []byte("MERCHANT"))
		if digits != "" {
			b = bytes.ReplaceAll(b, []byte(digits), []byte("00000000"))
		}
		return b
	}
}

func methodCompleted(t *testing.T, answers []recordedAnswer) bool {
	t.Helper()
	for _, a := range answers {
		var body struct {
			Authentication struct {
				ThreeDS2 struct {
					MethodCompleted bool `json:"methodCompleted"`
				} `json:"3ds2"`
			} `json:"authentication"`
		}
		if a.Method != http.MethodPut || !strings.HasSuffix(a.Path, "/transaction/auth") || json.Unmarshal(a.Body, &body) != nil {
			continue
		}
		if body.Authentication.ThreeDS2.MethodCompleted {
			return true
		}
	}
	return false
}

func TestSandboxScenarios(t *testing.T) {
	cfg := mpgstest.Config(t)
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			rec := &recording{}
			clientCfg := cfg
			if sc.wrongPassword {
				clientCfg.Password = "wrong"
			}
			client, err := mpgsclient.New(clientCfg, &http.Client{Timeout: 60 * time.Second, Transport: rec})
			require.NoError(t, err)
			r := &runner{
				t:       t,
				ctx:     ctx,
				a:       adapter.New(client, ""),
				attempt: newAttempt(uuid.New(), sc.payerIP),
				fill: func(session string) error {
					if sc.noCode {
						return mpgstest.FillCardWithoutSecurityCode(ctx, cfg, session, sc.card, sc.expiry)
					}
					return mpgstest.FillCard(ctx, cfg, session, sc.card, sc.expiry)
				},
				solve: func(step gateway.Step, result mpgstest.ChallengeResult) error {
					_, err := mpgstest.Challenge(ctx, step.NextAction.FormPost.URL, step.NextAction.FormPost.Fields, result, returnURL)
					return err
				},
				look: func(check *gateway.DeviceCheck) error {
					_, err := mpgstest.DeviceCheck(ctx, check.URL, check.Fields)
					return err
				},
			}
			for _, c := range sc.calls {
				o := r.run(c)
				next := ""
				if o.step.NextAction != nil {
					next = o.step.NextAction.Kind()
				}
				t.Logf("%s: status=%q next=%q err=%v", c.do, o.step.Status, next, o.err)
				if c.want != nil {
					c.want(t, o)
				}
			}
			if r.looked {
				require.True(t, methodCompleted(t, rec.answers), "MPGS saw the device check finish before Authenticate Payer")
			}
			if !*record {
				return
			}
			scrub := scrubber(cfg.MerchantID)
			f := fixture{AttemptID: r.attempt.ID}
			for _, a := range rec.answers {
				body := scrub(a.Body)
				require.True(t, json.Valid(body), "%s answered with something that is not JSON", sc.name)
				f.Answers = append(f.Answers, recordedAnswer{Method: a.Method, Path: string(scrub([]byte(a.Path))), Status: a.Status, Body: json.RawMessage(body)})
			}
			out, err := json.MarshalIndent(f, "", "  ")
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join("testdata", sc.name+".json"), append(out, '\n'), 0o644))
		})
	}
}
