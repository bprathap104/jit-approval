{{- define "approval-gate.namespace" -}}
{{- .Values.namespace | default .Release.Namespace -}}
{{- end -}}
