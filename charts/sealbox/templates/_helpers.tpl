{{/* Common labels */}}
{{- define "sealbox.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{- define "sealbox.fullname" -}}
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

{{- define "sealbox.selectorLabels" -}}
app.kubernetes.io/name: {{ include "sealbox.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{- define "sealbox.commonLabels" -}}
{{ include "sealbox.selectorLabels" . }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{/* Sealbox image */}}
{{- define "sealbox.image" -}}
{{- $tag := .Values.image.tag | default .Chart.AppVersion }}
{{- $digest := .Values.image.digest }}
{{- if $digest }}
{{- printf "%s:%s@%s" .Values.image.repository $tag $digest }}
{{- else }}
{{- printf "%s:%s" .Values.image.repository $tag }}
{{- end }}
{{- end }}

{{/* Valkey image */}}
{{- define "sealbox.valkey.image" -}}
{{- printf "%s:%s@%s" .Values.valkey.bundled.image.repository .Values.valkey.bundled.image.tag .Values.valkey.bundled.image.digest }}
{{- end }}

{{/* Valkey fullname */}}
{{- define "sealbox.valkey.name" -}}
{{- printf "%s-valkey" (include "sealbox.fullname" .) | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/* Valkey labels */}}
{{- define "sealbox.valkey.labels" -}}
app.kubernetes.io/name: valkey
app.kubernetes.io/instance: {{ .Release.Name }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{/* Valkey selector labels */}}
{{- define "sealbox.valkey.selectorLabels" -}}
app.kubernetes.io/name: valkey
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{/* Secret name for Valkey URL */}}
{{- define "sealbox.valkey.secretName" -}}
{{- if .Values.valkey.existingSecret }}
{{- .Values.valkey.existingSecret }}
{{- else }}
{{- include "sealbox.valkey.name" . }}
{{- end }}
{{- end }}

{{/* Valkey key inside the URL secret */}}
{{- define "sealbox.valkey.urlKey" -}}
{{- if .Values.valkey.existingSecret }}
{{- .Values.valkey.urlKey | quote }}
{{- else }}
{{- "url" | quote }}
{{- end }}
{{- end }}

{{/* Valkey password (plaintext).  Uses lookup so the password is stable
across upgrades – on first install randAlphaNum generates a new one, on
subsequent renders the existing Secret is read back. */}}
{{- define "sealbox.valkey.password" -}}
{{- $s := lookup "v1" "Secret" .Release.Namespace (include "sealbox.valkey.name" .) -}}
{{- if $s }}
{{- $s.data.password | b64dec }}
{{- else }}
{{- randAlphaNum 32 }}
{{- end }}
{{- end }}