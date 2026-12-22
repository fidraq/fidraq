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
