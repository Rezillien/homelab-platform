{{- define "gps-tracker-mosquitto.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "gps-tracker-mosquitto.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else if contains (include "gps-tracker-mosquitto.name" .) .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name (include "gps-tracker-mosquitto.name" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "gps-tracker-mosquitto.labels" -}}
{{ include "gps-tracker-mosquitto.selectorLabels" . }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" }}
{{- end -}}

{{/* Selectors are immutable, so they must not include the chart version. */}}
{{- define "gps-tracker-mosquitto.selectorLabels" -}}
app.kubernetes.io/name: {{ include "gps-tracker-mosquitto.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "gps-tracker-mosquitto.passwdSecretName" -}}
{{- if .Values.auth.existingPasswdSecret -}}
{{- .Values.auth.existingPasswdSecret -}}
{{- else -}}
{{- fail "auth.existingPasswdSecret is required when auth.allowAnonymous is false" -}}
{{- end -}}
{{- end -}}
