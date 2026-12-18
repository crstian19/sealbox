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

{{/* Directory the brand files are mounted at */}}
{{- define "sealbox.brand.dir" -}}
/var/lib/sealbox/brand
{{- end }}

{{/* Name of a chart-managed claim: <fullname>-<name> */}}
{{- define "sealbox.claimName" -}}
{{- printf "%s-%s" (include "sealbox.fullname" .root) .name | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/* Volume source of the blob store dir: an existing claim, the chart-managed
claim or an ephemeral emptyDir. */}}
{{- define "sealbox.blob.volume" -}}
{{- if .Values.blob.fs.existingClaim -}}
persistentVolumeClaim:
  claimName: {{ .Values.blob.fs.existingClaim }}
{{- else if .Values.blob.fs.persistence.enabled -}}
persistentVolumeClaim:
  claimName: {{ include "sealbox.claimName" (dict "root" . "name" "blobs") }}
{{- else -}}
emptyDir:
  sizeLimit: {{ .Values.blob.fs.emptyDirSizeLimit }}
{{- end -}}
{{- end }}

{{/* Volume source of the audit log dir when audit.mode=file. */}}
{{- define "sealbox.audit.volume" -}}
{{- if .Values.audit.existingClaim -}}
persistentVolumeClaim:
  claimName: {{ .Values.audit.existingClaim }}
{{- else if .Values.audit.persistence.enabled -}}
persistentVolumeClaim:
  claimName: {{ include "sealbox.claimName" (dict "root" . "name" "audit") }}
{{- else -}}
emptyDir: {}
{{- end -}}
{{- end }}

{{/* sealbox.quantityBytes turns a whole Kubernetes quantity ("10Gi") into
bytes, so _validate.tpl can compare a volume with a byte limit. It renders
nothing for a form it does not know. */}}
{{- define "sealbox.quantityBytes" -}}
{{- $units := dict "" 1 "k" 1000 "M" 1000000 "G" 1000000000 "T" 1000000000000 "Ki" 1024 "Mi" 1048576 "Gi" 1073741824 "Ti" 1099511627776 }}
{{- if regexMatch "^[0-9]+(Ki|Mi|Gi|Ti|k|M|G|T)?$" . }}
{{- mul (int64 (regexFind "^[0-9]+" .)) (get $units (regexFind "[A-Za-z]*$" .)) }}
{{- end }}
{{- end }}

{{/* sealbox.durationSeconds parses a Go duration ("24h", "5m", "1h30m") into
whole seconds, so the cross-field checks in _validate.tpl can compare two
durations. values.schema.json restricts the shape of every duration value. */}}
{{- define "sealbox.durationSeconds" -}}
{{- $total := 0 }}
{{- $mult := dict "ns" 0 "us" 0 "µs" 0 "ms" 0 "s" 1 "m" 60 "h" 3600 }}
{{- range (regexFindAll "[0-9]+(ms|ns|us|µs|s|m|h)" . -1) }}
{{- $unit := regexReplaceAll "[0-9]" . "" }}
{{- $total = add $total (mul (atoi (regexReplaceAll "[^0-9]" . "")) (get $mult $unit)) }}
{{- end }}
{{- $total }}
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

{{/* Connection URL for an external store, built from valkey.external. When an
existingSecret is set, the password is injected through the VALKEY_PASSWORD env
var (defined before this value in the container), so no secret appears here. */}}
{{- define "sealbox.valkey.externalURL" -}}
{{- $e := .Values.valkey.external -}}
{{- $scheme := ternary "rediss" "redis" $e.tls -}}
{{- $auth := "" -}}
{{- if $e.existingSecret -}}
{{- $auth = printf "%s:$(VALKEY_PASSWORD)@" $e.username -}}
{{- else if $e.username -}}
{{- $auth = printf "%s@" $e.username -}}
{{- end -}}
{{- printf "%s://%s%s:%d/%d" $scheme $auth $e.host (int $e.port) (int $e.db) -}}
{{- end }}

{{/* Name of the Secret holding the bundled Valkey password: the existing
Secret when configured, otherwise the chart-managed one. */}}
{{- define "sealbox.valkey.passwordSecretName" -}}
{{- if .Values.valkey.bundled.existingSecret -}}
{{- .Values.valkey.bundled.existingSecret -}}
{{- else -}}
{{- include "sealbox.valkey.name" . -}}
{{- end -}}
{{- end }}

{{/* Key inside the bundled Valkey password Secret. */}}
{{- define "sealbox.valkey.passwordSecretKey" -}}
{{- if .Values.valkey.bundled.existingSecret -}}
{{- .Values.valkey.bundled.passwordKey | quote -}}
{{- else -}}
{{- "password" | quote -}}
{{- end -}}
{{- end }}

{{/* Valkey password (plaintext). An explicit valkey.bundled.password wins.
Otherwise lookup reads the existing Secret back so the password is stable across
upgrades, and randAlphaNum generates one on first install. Not rendered when
valkey.bundled.existingSecret points at an existing Secret. */}}
{{- define "sealbox.valkey.password" -}}
{{- if .Values.valkey.bundled.password -}}
{{- .Values.valkey.bundled.password -}}
{{- else -}}
{{- $s := lookup "v1" "Secret" .Release.Namespace (include "sealbox.valkey.name" .) -}}
{{- if and $s $s.data $s.data.password -}}
{{- $s.data.password | b64dec -}}
{{- else -}}
{{- randAlphaNum 32 -}}
{{- end -}}
{{- end -}}
{{- end }}

{{/* ServiceAccount name for sealbox pods. */}}
{{- define "sealbox.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
{{- default (include "sealbox.fullname" .) .Values.serviceAccount.name -}}
{{- else -}}
{{- default "default" .Values.serviceAccount.name -}}
{{- end -}}
{{- end }}