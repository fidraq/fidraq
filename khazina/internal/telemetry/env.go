package telemetry

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
)

var (
	protocols = []string{"grpc", "http/protobuf"}
	samplers  = []string{"always_on", "always_off", "traceidratio", "parentbased_always_on", "parentbased_always_off", "parentbased_traceidratio"}
)

func checkEnv() error {
	for _, name := range []string{"OTEL_EXPORTER_OTLP_PROTOCOL", "OTEL_EXPORTER_OTLP_TRACES_PROTOCOL", "OTEL_EXPORTER_OTLP_METRICS_PROTOCOL", "OTEL_EXPORTER_OTLP_LOGS_PROTOCOL"} {
		if value, set := os.LookupEnv(name); set && !slices.Contains(protocols, value) {
			return fmt.Errorf("%s is %q; Khazina sends OpenTelemetry over %s", name, value, strings.Join(protocols, " or "))
		}
	}
	sampler, set := os.LookupEnv("OTEL_TRACES_SAMPLER")
	if set && !slices.Contains(samplers, sampler) {
		return fmt.Errorf("OTEL_TRACES_SAMPLER is %q; use one of %s", sampler, strings.Join(samplers, ", "))
	}
	arg, argSet := os.LookupEnv("OTEL_TRACES_SAMPLER_ARG")
	if !argSet {
		return nil
	}
	if !strings.HasSuffix(sampler, "traceidratio") {
		return fmt.Errorf("OTEL_TRACES_SAMPLER_ARG is set but OTEL_TRACES_SAMPLER is %q, which keeps no ratio; set OTEL_TRACES_SAMPLER to parentbased_traceidratio", sampler)
	}
	ratio, err := strconv.ParseFloat(arg, 64)
	if err != nil || ratio < 0 || ratio > 1 {
		return fmt.Errorf("OTEL_TRACES_SAMPLER_ARG is %q; use a number from 0 to 1, like 0.1 to keep one trace in ten", arg)
	}
	return nil
}
