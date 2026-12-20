package paymentsapi

import (
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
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
