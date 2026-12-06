{{- if and (not .Values.valkey.bundled.enabled) (not .Values.valkey.existingSecret) }}
{{- fail "valkey.bundled.enabled is false and valkey.existingSecret is empty: set valkey.existingSecret to a Secret holding the Valkey URL, or enable the bundled Valkey with valkey.bundled.enabled=true" }}
{{- end }}
{{- if and .Values.valkey.bundled.enabled .Values.valkey.existingSecret }}
{{- fail "valkey.existingSecret is set and valkey.bundled.enabled is true: pick one source for the Valkey URL (existing secret OR bundled Valkey), not both" }}
{{- end }}
{{- if ne (printf "%d" (int .Values.metrics.port)) (printf "%d" (int .Values.service.port)) }}
{{/* ok */}}
{{- else }}
{{- fail "metrics.port and service.port must differ" }}
{{- end }}