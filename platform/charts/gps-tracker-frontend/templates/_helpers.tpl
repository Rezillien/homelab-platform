{{- define "gps-tracker-frontend.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "gps-tracker-frontend.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else if contains (include "gps-tracker-frontend.name" .) .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name (include "gps-tracker-frontend.name" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "gps-tracker-frontend.labels" -}}
{{ include "gps-tracker-frontend.selectorLabels" . }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" }}
{{- end -}}

{{/* Selectors are immutable, so they must not include the chart version. */}}
{{- define "gps-tracker-frontend.selectorLabels" -}}
app.kubernetes.io/name: {{ include "gps-tracker-frontend.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}
