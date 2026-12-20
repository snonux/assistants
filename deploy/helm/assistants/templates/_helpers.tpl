{{/* Resource name: the release name, so two releases do not collide. */}}
{{- define "assistants.name" -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "assistants.labels" -}}
app.kubernetes.io/name: assistants
app.kubernetes.io/instance: {{ .Release.Name | quote }}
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


{{/* The browser pod's name and labels. The labels differ from the
     server pod's in the name, so that neither the Service nor the
     NetworkPolicy of one selects the other. */}}
{{- define "assistants.browser.name" -}}
{{- printf "%s-browser" (.Release.Name | trunc 55 | trimSuffix "-") -}}
{{- end -}}

{{- define "assistants.browser.labels" -}}
app.kubernetes.io/name: assistants-browser
app.kubernetes.io/instance: {{ .Release.Name | quote }}
{{- end -}}

{{- define "assistants.browser.image" -}}
{{- if .Values.browser.image.digest -}}
{{ .Values.browser.image.repository }}@{{ .Values.browser.image.digest }}
{{- else -}}
{{ .Values.browser.image.repository }}:{{ .Values.browser.image.tag }}
{{- end -}}
{{- end -}}

{{/* The egress rules both pods share: DNS, and the internet without the
     private, link-local and carrier-grade ranges. */}}
{{- define "assistants.egress" -}}
- to:
    - namespaceSelector:
        matchLabels:
          kubernetes.io/metadata.name: {{ .Values.networkPolicy.dnsNamespace }}
      podSelector:
        matchLabels:
          {{- toYaml .Values.networkPolicy.dnsPodLabels | nindent 10 }}
  ports:
    - {protocol: UDP, port: 53}
    - {protocol: TCP, port: 53}
- to:
    - ipBlock:
        cidr: 0.0.0.0/0
        except:
          - 10.0.0.0/8
          - 172.16.0.0/12
          - 192.168.0.0/16
          - 169.254.0.0/16
          - 100.64.0.0/10
          - 127.0.0.0/8
          {{- range .Values.networkPolicy.blockedCIDRs }}
          {{- if not (contains ":" .) }}
          - {{ . }}
          {{- end }}
          {{- end }}
    - ipBlock:
        cidr: ::/0
        except:
          - fc00::/7
          - fe80::/10
          - 64:ff9b::/96 # NAT64: every IPv4 address above again
          - ::1/128
          {{- range .Values.networkPolicy.blockedCIDRs }}
          {{- if contains ":" . }}
          - {{ . }}
          {{- end }}
          {{- end }}
{{- end -}}
