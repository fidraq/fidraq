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

{{- define "fidraq.monitorLabels" -}}
{{- mustMerge (fromYaml (include "fidraq.labels" .root)) (.extra | default dict) | toYaml -}}
{{- end -}}

{{- define "fidraq.selector" -}}
app.kubernetes.io/instance: {{ .root.Release.Name }}
app.kubernetes.io/name: {{ .name }}
{{- end -}}

{{- define "fidraq.tag" -}}
{{- .Values.image.tag | default .Chart.AppVersion -}}
{{- end -}}

{{- define "fidraq.image" -}}
{{ (index .root.Values .name).image.repository }}:{{ include "fidraq.tag" .root }}
{{- end -}}

{{- define "fidraq.database" -}}
{{- .Values.postgres.existingCluster | default .Values.postgres.name | default (printf "%s-db" (include "fidraq.name" .)) -}}
{{- end -}}

{{- define "fidraq.restoreCheck" -}}
{{- printf "%s-restore-check" (include "fidraq.database" .) -}}
{{- end -}}

{{- define "fidraq.backupSidecar" -}}
env:
  - name: AWS_REQUEST_CHECKSUM_CALCULATION
    value: {{ .Values.backups.checksums }}
  - name: AWS_RESPONSE_CHECKSUM_VALIDATION
    value: {{ .Values.backups.checksums }}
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

{{- define "fidraq.khazinaEnv" -}}
{{- $attributes := list "k8s.namespace.name=$(OTEL_K8S_NAMESPACE)" "k8s.pod.name=$(OTEL_K8S_POD_NAME)" "k8s.node.name=$(OTEL_K8S_NODE_NAME)" "k8s.container.name=khazina" -}}
{{- $rest := list -}}
{{- range .Values.khazina.extraEnv -}}
{{- if eq .name "OTEL_RESOURCE_ATTRIBUTES" -}}
{{- if or .valueFrom (not .value) -}}
{{- fail "khazina.extraEnv sets OTEL_RESOURCE_ATTRIBUTES without a plain value; give it one, like deployment.environment.name=production, so the chart can add the pod's namespace, name and node to it" -}}
{{- end -}}
{{- $attributes = append $attributes .value -}}
{{- else -}}
{{- $rest = append $rest . -}}
{{- end -}}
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
{{- with $rest }}
{{ toYaml . }}
{{- end }}
{{- end -}}

{{- define "fidraq.legal" -}}
{{- range $doc := list "terms" "privacy" -}}
{{- $urls := index $.Values.legal $doc -}}
{{- if and $urls.ar (not $urls.en) -}}
{{- fail (printf "legal.%s.ar is set, so set legal.%s.en too: English is the link every other language falls back to" $doc $doc) -}}
{{- end -}}
{{- end -}}
{{- if ne (empty .Values.legal.terms.en) (empty .Values.legal.privacy.en) -}}
{{- fail "set the terms and the privacy links together, or neither: legal.terms.en and legal.privacy.en" -}}
{{- end -}}
{{- end -}}
