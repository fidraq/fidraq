{{- define "fidraq.name" -}}
{{- .Release.Name | trunc 40 | trimSuffix "-" -}}
{{- end -}}

{{- define "fidraq.labels" -}}
app.kubernetes.io/part-of: fidraq
app.kubernetes.io/instance: {{ .Release.Name | quote }}
app.kubernetes.io/version: {{ include "fidraq.tag" . | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ .Chart.Name }}-{{ .Chart.Version }}
{{- end -}}

{{- define "fidraq.monitorLabels" -}}
{{- mustMerge (fromYaml (include "fidraq.labels" .root)) (.extra | default dict) | toYaml -}}
{{- end -}}

{{- define "fidraq.selector" -}}
app.kubernetes.io/instance: {{ .root.Release.Name | quote }}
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
{{- $own := dict "PORT" "the chart sets it to the port its Service and probes use" "ADMIN_ADDR" "the chart sets it to the port its probes and PodMonitor use" "DATABASE_URL" "the chart reads it from the database's own Secret; point at another database with postgres.existingCluster" "PGSSLMODE" "the chart always checks the database's certificate" "PGSSLROOTCERT" "the chart always checks the database's certificate" "ENCRYPTION_KEY" "put it in the Secret that secrets.existingSecret names" "SMTP_PASSWORD" "put it in the Secret that secrets.existingSecret names" "MAIL_FROM" "set smtp.from instead" "SMTP_ADDR" "set smtp.addr instead" "SMTP_USERNAME" "set smtp.username instead" "DASHBOARD_URL" "set hosts.dashboard instead" "API_URL" "set hosts.api instead" "CHECKOUT_URL" "set hosts.checkout instead" "TRUSTED_PROXIES" "set trustedProxies instead" "SIGN_IN_ALLOWED_EMAILS" "set signIn.allowedEmails instead" "SIGN_IN_CONTACT" "set signIn.contact instead" "LEGAL_TERMS_URL_EN" "set legal.terms.en instead" "LEGAL_TERMS_URL_AR" "set legal.terms.ar instead" "LEGAL_PRIVACY_URL_EN" "set legal.privacy.en instead" "LEGAL_PRIVACY_URL_AR" "set legal.privacy.ar instead" "OTEL_K8S_NAMESPACE" "the chart fills it from the pod" "OTEL_K8S_POD_NAME" "the chart fills it from the pod" "OTEL_K8S_NODE_NAME" "the chart fills it from the pod" -}}
{{- $seen := dict -}}
{{- range .Values.khazina.extraEnv -}}
{{- if hasKey $own .name -}}
{{- fail (printf "khazina.extraEnv sets %s, which the chart sets itself: %s" .name (get $own .name)) -}}
{{- end -}}
{{- if hasKey $seen .name -}}
{{- fail (printf "khazina.extraEnv sets %s twice; keep one" .name) -}}
{{- end -}}
{{- $_ := set $seen .name true -}}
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

{{- define "fidraq.hosts" -}}
{{- range $other := list "api" "checkout" -}}
{{- if eq $.Values.hosts.dashboard (index $.Values.hosts $other) -}}
{{- fail (printf "hosts.dashboard and hosts.%s are both %s; the dashboard needs a host name of its own, because another program serves it" $other $.Values.hosts.dashboard) -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{- define "fidraq.smtp" -}}
{{- if hasSuffix ":465" .Values.smtp.addr -}}
{{- fail (printf "smtp.addr is %s, and port 465 starts TLS before SMTP, which Fidraq does not speak; use your provider's STARTTLS port instead, usually 587" .Values.smtp.addr) -}}
{{- end -}}
{{- end -}}

{{- define "fidraq.drain" -}}
{{- if gt (int .Values.drainSeconds) 0 -}}
lifecycle:
  preStop:
    sleep:
      seconds: {{ .Values.drainSeconds }}
{{- end -}}
{{- end -}}

{{- define "fidraq.cel" -}}
{{- . | replace "\\" "\\\\" | replace "'" "\\'" -}}
{{- end -}}
