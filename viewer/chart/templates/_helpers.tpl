{{/* Chart name */}}
{{- define "argo-diff-viewer.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/* Fully qualified app name */}}
{{- define "argo-diff-viewer.fullname" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- $name := default .Chart.Name .Values.nameOverride }}
{{- if contains $name .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}
{{- end }}

{{/* Common labels */}}
{{- define "argo-diff-viewer.labels" -}}
helm.sh/chart: {{ .Chart.Name }}-{{ .Chart.Version | replace "+" "_" }}
{{ include "argo-diff-viewer.selectorLabels" . }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{/* Selector labels */}}
{{- define "argo-diff-viewer.selectorLabels" -}}
app.kubernetes.io/name: {{ include "argo-diff-viewer.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{/*
ingress-middlewares — builds the
`traefik.ingress.kubernetes.io/router.middlewares` annotation value from
`.middlewares` (map of name→bool) and `.availableMiddlewares` (registry).
Mirrors the helper in infra/padoa-charts/static-nginx.
*/}}
{{- define "argo-diff-viewer.ingress-middlewares" }}
{{- $availableMiddlewares:= .availableMiddlewares }}
{{- $ingressMiddlewares := .middlewares }}
{{- $middlewares := list }}
{{- range $name, $enabled := $ingressMiddlewares }}
  {{- if $enabled }}
    {{- $middleware := get $availableMiddlewares $name }}
    {{- $middlewares = append $middlewares (tpl ( printf "%s-%s@kubernetescrd" $middleware.namespace $middleware.name ) $) }}
  {{- end }}
{{- end -}}
  {{- if (len $middlewares) }}
traefik.ingress.kubernetes.io/router.middlewares: {{ join "," $middlewares }}
  {{- end }}
{{- end -}}
