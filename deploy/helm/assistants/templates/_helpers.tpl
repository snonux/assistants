{{/* Resource name: the release name, so two releases do not collide. */}}
{{- define "assistants.name" -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "assistants.labels" -}}
app.kubernetes.io/name: assistants
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{/* Image reference: a digest wins over the tag. */}}
{{- define "assistants.image" -}}
{{- if .Values.image.digest -}}
{{ .Values.image.repository }}@{{ .Values.image.digest }}
{{- else -}}
{{ .Values.image.repository }}:{{ .Values.image.tag }}
{{- end -}}
{{- end -}}

{{/* One volume: its claim with persistence, an emptyDir without. */}}
{{- define "assistants.volume" -}}
{{- $root := index . 0 -}}{{- $key := index . 1 -}}
{{- $v := index $root.Values.persistence $key -}}
- name: {{ $key }}
  {{- if $root.Values.persistence.enabled }}
  persistentVolumeClaim:
    claimName: {{ $v.existingClaim | default (printf "%s-%s" (include "assistants.name" $root) $key) }}
  {{- else }}
  emptyDir: {}
  {{- end }}
{{- end -}}
