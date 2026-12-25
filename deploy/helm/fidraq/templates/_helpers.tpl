{{- define "fidraq.name" -}}
{{- .Release.Name | trunc 40 | trimSuffix "-" -}}
{{- end -}}

{{- define "fidraq.labels" -}}
app.kubernetes.io/part-of: fidraq
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ include "fidraq.tag" . | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ .Chart.Name }}-{{ .Chart.Version }}
{{- end -}}

{{- define "fidraq.selector" -}}
app.kubernetes.io/instance: {{ .root.Release.Name }}
app.kubernetes.io/name: {{ .name }}
{{- end -}}

{{- define "fidraq.tag" -}}
{{- .Values.image.tag | default .Chart.AppVersion -}}
{{- end -}}

{{- define "fidraq.image" -}}
{{ .root.Values.image.registry }}/{{ .name }}:{{ include "fidraq.tag" .root }}
{{- end -}}

{{- define "fidraq.database" -}}
{{- .Values.postgres.existingCluster | default .Values.postgres.name | default (printf "%s-db" (include "fidraq.name" .)) -}}
{{- end -}}

{{- define "fidraq.secret" -}}
{{- required "secrets.existingSecret must name a Secret with ENCRYPTION_KEY and SMTP_PASSWORD; the chart never makes secrets for you" .Values.secrets.existingSecret -}}
{{- end -}}

{{- define "fidraq.podSecurity" -}}
runAsNonRoot: true
runAsUser: 65532
runAsGroup: 65532
fsGroup: 65532
seccompProfile:
  type: RuntimeDefault
{{- end -}}

{{- define "fidraq.containerSecurity" -}}
allowPrivilegeEscalation: false
readOnlyRootFilesystem: true
capabilities:
  drop: [ALL]
{{- end -}}

{{- define "fidraq.spread" -}}
topologySpreadConstraints:
  - maxSkew: 1
    topologyKey: kubernetes.io/hostname
    whenUnsatisfiable: ScheduleAnyway
    labelSelector:
      matchLabels:
        {{- include "fidraq.selector" . | nindent 8 }}
{{- end -}}

{{- define "fidraq.opentelemetry" -}}
{{- $o := .Values.opentelemetry -}}
{{- if $o.endpoint -}}
{{- if not (has $o.protocol (list "grpc" "http/protobuf")) -}}
{{- fail (printf "opentelemetry.protocol is %q; use grpc or http/protobuf" $o.protocol) -}}
{{- end -}}
{{- $attributes := list "k8s.namespace.name=$(OTEL_K8S_NAMESPACE)" "k8s.pod.name=$(OTEL_K8S_POD_NAME)" "k8s.node.name=$(OTEL_K8S_NODE_NAME)" "k8s.container.name=khazina" -}}
{{- range $key, $value := $o.resourceAttributes -}}
{{- if regexMatch "[,=%]" (printf "%s%s" $key (toString $value)) -}}
{{- fail (printf "opentelemetry.resourceAttributes %s: names and values cannot contain a comma, an equals sign or a percent sign" $key) -}}
{{- end -}}
{{- $attributes = append $attributes (printf "%s=%s" $key (toString $value)) -}}
{{- end -}}
- name: OTEL_K8S_NAMESPACE
  valueFrom:
    fieldRef:
      fieldPath: metadata.namespace
- name: OTEL_K8S_POD_NAME
  valueFrom:
    fieldRef:
      fieldPath: metadata.name
- name: OTEL_K8S_NODE_NAME
  valueFrom:
    fieldRef:
      fieldPath: spec.nodeName
- name: OTEL_RESOURCE_ATTRIBUTES
  value: {{ join "," $attributes | quote }}
- name: OTEL_EXPORTER_OTLP_ENDPOINT
  value: {{ $o.endpoint | quote }}
- name: OTEL_EXPORTER_OTLP_PROTOCOL
  value: {{ $o.protocol | quote }}
{{- with $o.headersSecret }}
- name: OTEL_EXPORTER_OTLP_HEADERS
  valueFrom:
    secretKeyRef:
      name: {{ . }}
      key: OTEL_EXPORTER_OTLP_HEADERS
{{- end }}
- name: OTEL_TRACES_EXPORTER
  value: {{ ternary "otlp" "none" $o.traces | quote }}
- name: OTEL_METRICS_EXPORTER
  value: {{ ternary "otlp" "none" $o.metrics | quote }}
- name: OTEL_LOGS_EXPORTER
  value: {{ ternary "otlp" "none" $o.logs | quote }}
- name: OTEL_TRACES_SAMPLER
  value: {{ $o.sampler | quote }}
- name: OTEL_TRACES_SAMPLER_ARG
  value: {{ $o.samplerRatio | quote }}
{{- end -}}
{{- end -}}
