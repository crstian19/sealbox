{{/*
Cross-field checks. Every rendered resource that depends on these settings
includes "sealbox.validate" (configmap.yaml does), so an impossible
combination fails the render instead of crash-looping the pod on startup.
*/}}
{{- define "sealbox.validate" -}}
{{- if and (not .Values.valkey.bundled.enabled) (not .Values.valkey.existingSecret) }}
{{- fail "valkey.bundled.enabled is false and valkey.existingSecret is empty: set valkey.existingSecret to a Secret holding the Valkey URL, or enable the bundled Valkey with valkey.bundled.enabled=true" }}
{{- end }}
{{- if and .Values.valkey.bundled.enabled .Values.valkey.existingSecret }}
{{- fail "valkey.existingSecret is set and valkey.bundled.enabled is true: pick one source for the Valkey URL (existing secret OR bundled Valkey), not both" }}
{{- end }}
{{- if and .Values.valkey.bundled.existingSecret (not .Values.valkey.bundled.enabled) }}
{{- fail "valkey.bundled.existingSecret is set but valkey.bundled.enabled is false: enable the bundled Valkey or remove the reference" }}
{{- end }}
{{- if and .Values.valkey.bundled.existingSecret .Values.valkey.bundled.password }}
{{- fail "valkey.bundled.existingSecret and valkey.bundled.password are mutually exclusive: pick the existing Secret OR an explicit password" }}
{{- end }}
{{- if eq (int .Values.metrics.port) (int .Values.service.port) }}
{{- fail "metrics.port and service.port must differ" }}
{{- end }}
{{- if gt (int .Values.config.defaultViews) (int .Values.config.maxViews) }}
{{- fail "config.defaultViews must not exceed config.maxViews" }}
{{- end }}
{{- if gt (include "sealbox.durationSeconds" .Values.config.defaultExpiry | int) (include "sealbox.durationSeconds" .Values.config.maxExpiry | int) }}
{{- fail "config.defaultExpiry must not exceed config.maxExpiry" }}
{{- end }}
{{- if lt (include "sealbox.durationSeconds" .Values.config.requestMaxTTL | int) 604800 }}
{{- fail "config.requestMaxTTL must not be below 168h, the fixed default lifetime of a request" }}
{{- end }}
{{- if ne .Values.auth.mode "off" }}
{{- if not .Values.auth.publicURL }}
{{- fail "auth.publicURL is required when auth.mode is not off: it is the base of the OAuth redirect URI" }}
{{- end }}
{{- if not .Values.auth.existingSecret }}
{{- fail "auth.existingSecret is required when auth.mode is not off: the session key and the client secret never go into a ConfigMap" }}
{{- end }}
{{- end }}
{{- if and (eq .Values.auth.mode "oidc") (not .Values.auth.oidc.issuer) }}
{{- fail "auth.mode=oidc requires auth.oidc.issuer" }}
{{- end }}
{{- if and (eq .Values.auth.mode "oidc") (not .Values.auth.oidc.clientID) }}
{{- fail "auth.mode=oidc requires auth.oidc.clientID" }}
{{- end }}
{{- if eq .Values.auth.mode "github" }}
{{- if not .Values.auth.github.clientID }}
{{- fail "auth.mode=github requires auth.github.clientID" }}
{{- end }}
{{- if and (not .Values.auth.github.orgs) (not .Values.auth.github.allowAny) }}
{{- fail "auth.mode=github requires auth.github.orgs or auth.github.allowAny=true: an empty org list would accept every GitHub user" }}
{{- end }}
{{- end }}
{{- if and (eq .Values.audit.mode "file") (not .Values.audit.file) }}
{{- fail "audit.mode=file requires audit.file: the path of the JSON-lines log" }}
{{- end }}
{{- if and (eq .Values.audit.mode "file") (gt (int .Values.replicas) 1) }}
{{- fail "audit.mode=file with replicas > 1 writes one log per pod: use audit.mode=stdout for a multi-replica deployment" }}
{{- end }}
{{- if eq .Values.blob.backend "s3" }}
{{- if not .Values.blob.s3.endpoint }}
{{- fail "blob.backend=s3 requires blob.s3.endpoint" }}
{{- end }}
{{- if not .Values.blob.s3.bucket }}
{{- fail "blob.backend=s3 requires blob.s3.bucket" }}
{{- end }}
{{- end }}
{{- if and (eq .Values.blob.backend "fs") (gt (int .Values.replicas) 1) (not .Values.blob.fs.existingClaim) }}
{{- fail "blob.backend=fs with replicas > 1 needs a shared Claim: set blob.fs.existingClaim to a ReadWriteMany PersistentVolumeClaim, or use blob.backend=s3" }}
{{- end }}
{{- if and (eq .Values.blob.backend "fs") (not .Values.blob.fs.existingClaim) }}
{{- $size := .Values.blob.fs.persistence.enabled | ternary .Values.blob.fs.persistence.size .Values.blob.fs.emptyDirSizeLimit }}
{{- $bytes := include "sealbox.quantityBytes" $size }}
{{- if and $bytes (gt (int64 .Values.config.maxStoredBytes) (int64 $bytes)) }}
{{- fail (printf "config.maxStoredBytes (%d) is larger than the blob volume (%s): uploads would fill it before the cap refuses them" (int64 .Values.config.maxStoredBytes) $size) }}
{{- end }}
{{- end }}
{{- if and .Values.audit.persistence.enabled .Values.audit.existingClaim }}
{{- fail "audit.existingClaim and audit.persistence.enabled are mutually exclusive: pick the existing claim OR the chart-managed one" }}
{{- end }}
{{- if and .Values.blob.fs.persistence.enabled .Values.blob.fs.existingClaim }}
{{- fail "blob.fs.existingClaim and blob.fs.persistence.enabled are mutually exclusive: pick the existing claim OR the chart-managed one" }}
{{- end }}
{{- end }}
