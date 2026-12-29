package paymentsapi

import (
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/genproto/googleapis/api/visibility"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	openapiv3 "github.com/fidraq/fidraq/khazina/internal/transport/proto/gnostic/openapi/v3"
)

func TestEveryPublicMethodHasARESTRoute(t *testing.T) {
	services := Register(connect.NewServer(), Services{})
	require.NotEmpty(t, services)
	for _, name := range services {
		d, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(name))
		require.NoError(t, err, name)
		methods := d.(protoreflect.ServiceDescriptor).Methods()
		for i := range methods.Len() {
			m := methods.Get(i)
			rule, ok := proto.GetExtension(m.Options(), annotations.E_Http).(*annotations.HttpRule)
			require.True(t, ok && rule.GetPattern() != nil, "%s has no google.api.http route, so REST clients and the OpenAPI file cannot reach it", m.FullName())
		}
	}
}

func TestTheFieldsOnlyTheDashboardSendsAreKnown(t *testing.T) {
	var marked []string
	seen := map[protoreflect.FullName]bool{}
	for _, name := range Register(connect.NewServer(), Services{}) {
		d, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(name))
		require.NoError(t, err, name)
		methods := d.(protoreflect.ServiceDescriptor).Methods()
		for i := range methods.Len() {
			request := methods.Get(i).Input()
			if seen[request.FullName()] {
				continue
			}
			seen[request.FullName()] = true
			fields := request.Fields()
			for j := range fields.Len() {
				f := fields.Get(j)
				rule, _ := proto.GetExtension(f.Options(), visibility.E_FieldVisibility).(*visibility.VisibilityRule)
				if rule.GetRestriction() == "" || f.Name() == "account_id" || f.Name() == "environment" {
					continue
				}
				require.Equal(t, "DASHBOARD", rule.GetRestriction(), f.FullName())
				marked = append(marked, string(f.FullName()))
			}
		}
	}
	require.Equal(t, []string{"fidraq.payments.v1.ListPaymentIntentsRequest.needs_attention"}, marked, "a field hidden from the public reference is still read from an API key unless its handler refuses it: refuse the new one with dashboardField, test that, then add it here")
}

func TestEveryPublicMethodDocumentsTheErrorBody(t *testing.T) {
	const want = "#/components/schemas/fidraq.payments.v1.ErrorResponse"
	for _, name := range Register(connect.NewServer(), Services{}) {
		d, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(name))
		require.NoError(t, err, name)
		methods := d.(protoreflect.ServiceDescriptor).Methods()
		for i := range methods.Len() {
			m := methods.Get(i)
			operation, _ := proto.GetExtension(m.Options(), openapiv3.E_Operation).(*openapiv3.Operation)
			var documented []string
			for _, answer := range operation.GetResponses().GetResponseOrReference() {
				if answer.GetName() != "default" {
					continue
				}
				for _, content := range answer.GetValue().GetResponse().GetContent().GetAdditionalProperties() {
					documented = append(documented, content.GetName()+" "+content.GetValue().GetSchema().GetReference().GetXRef())
				}
			}
			require.Equal(t, []string{"application/json " + want}, documented, "%s must say its errors answer with ErrorResponse, or the OpenAPI file documents another body than the API sends", m.FullName())
		}
	}
}
