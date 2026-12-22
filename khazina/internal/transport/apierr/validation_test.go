package apierr

import (
	"context"
	"strings"
	"testing"

	"buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"buf.build/go/protovalidate"
	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/language"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/fidraq/fidraq/khazina/internal/i18n"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	checkoutpbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/checkout/v1"
	_ "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/auth/v1"
	_ "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/gateway/v1"
	_ "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/workspace/v1"
	_ "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/payments/v1"
)

func rulesIn(rules protoreflect.Message, prefix string, out map[string]string, where string) {
	rules.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		name := string(fd.Name())
		switch {
		case name == "ignore" && prefix == "":
		case name == "cel":
			for i := range v.List().Len() {
				out[v.List().Get(i).Message().Interface().(*validate.Rule).GetId()] = where
			}
		case fd.Kind() == protoreflect.MessageKind && prefix == "":
			rulesIn(v.Message(), name+".", out, where)
		case fd.Kind() == protoreflect.MessageKind && (prefix+name == "repeated.items" || prefix+name == "map.keys" || prefix+name == "map.values"):
			rulesIn(v.Message(), "", out, where)
		default:
			ids := predefinedIDs(fd)
			if len(ids) == 0 {
				ids = []string{prefix + name}
			}
			for _, id := range ids {
				out[id] = where
			}
		}
		return true
	})
}

func predefinedIDs(rule protoreflect.FieldDescriptor) []string {
	predefined, ok := proto.GetExtension(rule.Options(), validate.E_Predefined).(*validate.PredefinedRules)
	if !ok || predefined == nil {
		return nil
	}
	ids := make([]string, 0, len(predefined.GetCel()))
	for _, c := range predefined.GetCel() {
		ids = append(ids, c.GetId())
	}
	return ids
}

func declaredRules(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	protoregistry.GlobalFiles.RangeFiles(func(fd protoreflect.FileDescriptor) bool {
		if !strings.HasPrefix(fd.Path(), "fidraq/") {
			return true
		}
		var walk func(protoreflect.MessageDescriptors)
		walk = func(messages protoreflect.MessageDescriptors) {
			for i := range messages.Len() {
				m := messages.Get(i)
				for j := range m.Fields().Len() {
					f := m.Fields().Get(j)
					if rules, ok := proto.GetExtension(f.Options(), validate.E_Field).(*validate.FieldRules); ok && rules != nil {
						rulesIn(rules.ProtoReflect(), "", out, string(f.FullName()))
					}
				}
				for j := range m.Oneofs().Len() {
					o := m.Oneofs().Get(j)
					if rules, ok := proto.GetExtension(o.Options(), validate.E_Oneof).(*validate.OneofRules); ok && rules.GetRequired() {
						out["required"] = string(o.FullName())
					}
				}
				walk(m.Messages())
			}
		}
		walk(fd.Messages())
		return true
	})
	require.NotEmpty(t, out)
	return out
}

func TestEveryValidationRuleOurAPIsDeclareHasItsOwnReason(t *testing.T) {
	for rule, where := range declaredRules(t) {
		_, ok := ruleReasons[rule]
		require.True(t, ok, "rule %q on %s has no reason, so callers would get a vague message", rule, where)
	}
}

func TestAnInvalidRequestNamesEveryBadFieldInTheCallersLanguage(t *testing.T) {
	err := protovalidate.Validate(&checkoutpbv1.CreateAttemptRequest{PaymentIntentId: "pi_short"})
	require.Error(t, err)
	var invalid *protovalidate.ValidationError
	require.ErrorAs(t, err, &invalid)

	ctx := i18n.WithLanguage(context.Background(), language.Arabic)
	out := decode(t, badRequest(ctx, invalid))

	require.Equal(t, connect.CodeInvalidArgument, out.code)
	fields := map[string]string{}
	for _, v := range violations(t, badRequest(ctx, invalid)) {
		fields[v.GetField()] = v.GetReason()
		require.Equal(t, "ar", v.GetLocalizedMessage().GetLocale())
		require.NotContains(t, v.GetLocalizedMessage().GetMessage(), "{")
		require.NotContains(t, v.GetDescription(), "{")
	}
	require.Equal(t, map[string]string{
		"payment_intent_id": string(reason.FieldPattern),
		"idempotency_key":   string(reason.FieldRequired),
		"browser":           string(reason.FieldRequired),
		"method":            string(reason.FieldRequired),
	}, fields, "every bad field is named with its own reason")
	require.Contains(t, []string{string(reason.FieldPattern), string(reason.FieldRequired)}, out.info.GetReason())
}
