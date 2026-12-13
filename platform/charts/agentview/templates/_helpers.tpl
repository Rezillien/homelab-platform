{{- define "agentview.name" -}}
{{- .Chart.Name -}}
{{- end -}}

{{- define "agentview.labels" -}}
{{ include "agentview.selectorLabels" . }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" }}
{{- end -}}

{{/* Selectors are immutable, so they must not include the chart version. */}}
{{- define "agentview.selectorLabels" -}}
app.kubernetes.io/name: {{ include "agentview.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{/*
The hard floor at the RBAC layer: values can never grant these, whatever
they say. The code refuses them too; this keeps the ceiling
honest on its own.
*/}}
{{- define "agentview.checkRules" -}}
{{- range . }}
{{- range .apiGroups }}{{ if eq . "*" }}{{ fail "rbac: no wildcard API groups" }}{{ end }}{{ end }}
{{- range .resources }}
{{- if or (eq . "*") (eq . "secrets") (eq . "serviceaccounts/token") (hasSuffix "/exec" .) (hasSuffix "/attach" .) (hasSuffix "/portforward" .) (hasSuffix "/proxy" .) }}
{{- fail (printf "rbac: %q can never be granted to AgentView" .) }}
{{- end }}
{{- end }}
{{- end }}
{{- end -}}
