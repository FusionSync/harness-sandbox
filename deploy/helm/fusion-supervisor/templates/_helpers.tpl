{{/*
Expand the name of the chart.
*/}}
{{- define "fusion-supervisor.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/*
Create a default fully qualified app name.
*/}}
{{- define "fusion-supervisor.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- $name := default .Chart.Name .Values.nameOverride -}}
{{- if contains $name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{/*
Component fullnames.
*/}}
{{- define "fusion-supervisor.controlFullname" -}}
{{- printf "%s-control" (include "fusion-supervisor.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "fusion-supervisor.supervisorFullname" -}}
{{- printf "%s-supervisor" (include "fusion-supervisor.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "fusion-supervisor.storageClaimName" -}}
{{- if .Values.storage.existingClaim -}}
{{- .Values.storage.existingClaim -}}
{{- else -}}
{{- printf "%s-storage" (include "fusion-supervisor.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "fusion-supervisor.managedSecretName" -}}
{{- printf "%s-secrets" (include "fusion-supervisor.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "fusion-supervisor.controlServiceAccountName" -}}
{{- if .Values.control.serviceAccount.create -}}
{{- default (include "fusion-supervisor.controlFullname" .) .Values.control.serviceAccount.name -}}
{{- else -}}
{{- default "default" .Values.control.serviceAccount.name -}}
{{- end -}}
{{- end -}}

{{/*
Common labels.
*/}}
{{- define "fusion-supervisor.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "fusion-supervisor.labels" -}}
helm.sh/chart: {{ include "fusion-supervisor.chart" . }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
app.kubernetes.io/part-of: fusion-supervisor
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
{{- end -}}

{{- define "fusion-supervisor.controlSelectorLabels" -}}
app.kubernetes.io/name: {{ include "fusion-supervisor.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/component: control
{{- end -}}

{{- define "fusion-supervisor.supervisorSelectorLabels" -}}
app.kubernetes.io/name: {{ include "fusion-supervisor.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/component: supervisor
{{- end -}}

{{/*
Resolve container image with optional global.imageRegistry prefix.
Usage: include "fusion-supervisor.image" (dict "global" .Values.global "image" .Values.image "appVersion" .Chart.AppVersion)
*/}}
{{- define "fusion-supervisor.image" -}}
{{- $registry := .global.imageRegistry -}}
{{- $repo := .image.repository -}}
{{- $tag := default .appVersion .image.tag -}}
{{- if $registry -}}
{{- printf "%s/%s:%s" (trimSuffix "/" $registry) $repo $tag -}}
{{- else -}}
{{- printf "%s:%s" $repo $tag -}}
{{- end -}}
{{- end -}}

{{/*
Supervisor container securityContext switched by .Values.supervisor.securityProfile (L1 | L0).
Red line: always non-root UID 1000.
*/}}
{{- define "fusion-supervisor.supervisorSecurityContext" -}}
{{- $profile := default "L1" .Values.supervisor.securityProfile -}}
{{- if eq $profile "L0" -}}
privileged: false
procMount: Unmasked
runAsUser: 1000
runAsGroup: 1000
runAsNonRoot: true
readOnlyRootFilesystem: true
allowPrivilegeEscalation: false
capabilities:
  drop:
    - ALL
seccompProfile:
  type: Localhost
  localhostProfile: {{ .Values.supervisor.l0Profiles.seccompLocalhostProfile | default "profiles/fusion-bwrap.json" }}
appArmorProfile:
  type: Localhost
  localhostProfile: {{ .Values.supervisor.l0Profiles.appArmorLocalhostProfile | default "fusion-bwrap" }}
{{- else if eq $profile "L1" -}}
privileged: true
runAsUser: 1000
runAsGroup: 1000
runAsNonRoot: true
readOnlyRootFilesystem: true
{{- else -}}
{{- fail (printf "unsupported supervisor.securityProfile %q (must be L1 or L0)" $profile) -}}
{{- end -}}
{{- end -}}

{{/*
Resolve supervisor auth secret name (existingSecret takes precedence over managed secret).
*/}}
{{- define "fusion-supervisor.supervisorSecretName" -}}
{{- if .Values.supervisor.existingSecret -}}
{{- .Values.supervisor.existingSecret -}}
{{- else if .Values.secrets.create -}}
{{- include "fusion-supervisor.managedSecretName" . -}}
{{- end -}}
{{- end -}}

{{- define "fusion-supervisor.controlAuthSecretName" -}}
{{- if .Values.control.auth.existingSecret -}}
{{- .Values.control.auth.existingSecret -}}
{{- else if .Values.secrets.create -}}
{{- include "fusion-supervisor.managedSecretName" . -}}
{{- end -}}
{{- end -}}

{{- define "fusion-supervisor.controlIceSecretName" -}}
{{- if .Values.control.ice.existingSecret -}}
{{- .Values.control.ice.existingSecret -}}
{{- else if and .Values.secrets.create .Values.secrets.turnSharedSecret -}}
{{- include "fusion-supervisor.managedSecretName" . -}}
{{- end -}}
{{- end -}}
