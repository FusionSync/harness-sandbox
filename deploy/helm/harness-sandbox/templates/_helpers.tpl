{{/*
Expand the name of the chart.
*/}}
{{- define "harness-sandbox.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/*
Create a default fully qualified app name.
*/}}
{{- define "harness-sandbox.fullname" -}}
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
{{- define "harness-sandbox.controlFullname" -}}
{{- printf "%s-control" (include "harness-sandbox.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "harness-sandbox.supervisorFullname" -}}
{{- printf "%s-supervisor" (include "harness-sandbox.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "harness-sandbox.storageClaimName" -}}
{{- if .Values.storage.existingClaim -}}
{{- .Values.storage.existingClaim -}}
{{- else -}}
{{- printf "%s-storage" (include "harness-sandbox.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "harness-sandbox.managedSecretName" -}}
{{- printf "%s-secrets" (include "harness-sandbox.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "harness-sandbox.controlServiceAccountName" -}}
{{- if .Values.control.serviceAccount.create -}}
{{- default (include "harness-sandbox.controlFullname" .) .Values.control.serviceAccount.name -}}
{{- else -}}
{{- default "default" .Values.control.serviceAccount.name -}}
{{- end -}}
{{- end -}}

{{/*
Common labels.
*/}}
{{- define "harness-sandbox.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "harness-sandbox.labels" -}}
helm.sh/chart: {{ include "harness-sandbox.chart" . }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
app.kubernetes.io/part-of: harness-sandbox
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
{{- end -}}

{{- define "harness-sandbox.controlSelectorLabels" -}}
app.kubernetes.io/name: {{ include "harness-sandbox.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/component: control
{{- end -}}

{{- define "harness-sandbox.supervisorSelectorLabels" -}}
app.kubernetes.io/name: {{ include "harness-sandbox.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/component: supervisor
{{- end -}}

{{/*
Resolve container image with optional global.imageRegistry prefix.
Usage: include "harness-sandbox.image" (dict "global" .Values.global "image" .Values.image "appVersion" .Chart.AppVersion)
*/}}
{{- define "harness-sandbox.image" -}}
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
{{- define "harness-sandbox.supervisorSecurityContext" -}}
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
  localhostProfile: {{ .Values.supervisor.l0Profiles.seccompLocalhostProfile | default "profiles/harness-bwrap.json" }}
appArmorProfile:
  type: Localhost
  localhostProfile: {{ .Values.supervisor.l0Profiles.appArmorLocalhostProfile | default "harness-bwrap" }}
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
{{- define "harness-sandbox.supervisorSecretName" -}}
{{- if .Values.supervisor.existingSecret -}}
{{- .Values.supervisor.existingSecret -}}
{{- else if .Values.secrets.create -}}
{{- include "harness-sandbox.managedSecretName" . -}}
{{- end -}}
{{- end -}}

{{- define "harness-sandbox.controlAuthSecretName" -}}
{{- if .Values.control.auth.existingSecret -}}
{{- .Values.control.auth.existingSecret -}}
{{- else if .Values.secrets.create -}}
{{- include "harness-sandbox.managedSecretName" . -}}
{{- end -}}
{{- end -}}

{{- define "harness-sandbox.controlIceSecretName" -}}
{{- if .Values.control.ice.existingSecret -}}
{{- .Values.control.ice.existingSecret -}}
{{- else if and .Values.secrets.create .Values.secrets.turnSharedSecret -}}
{{- include "harness-sandbox.managedSecretName" . -}}
{{- end -}}
{{- end -}}
