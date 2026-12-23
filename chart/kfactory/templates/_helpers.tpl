{{/* Labels on every object of the chart. */}}
{{- define "kfactory.labels" -}}
app.kubernetes.io/name: kfactory
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ .Chart.Name }}-{{ .Chart.Version }}
{{- end }}

{{/* A value as text, with a number in plain digits. Helm reads the numbers of a values file as
     floats, which toString and quote print as 1.234567e+06 from seven digits up; toJson does not.
     A string stays as it is, and an unset value is empty. */}}
{{- define "kfactory.plain" -}}
{{- if kindIs "string" . }}{{ . }}{{ else if not (kindIs "invalid" .) }}{{ toJson . }}{{ end -}}
{{- end }}

{{/* The image all kfactory workloads run; the tag defaults to the chart's appVersion. */}}
{{- define "kfactory.image" -}}
{{- printf "%s:%s" (.Values.image.repository | default "") (include "kfactory.plain" (.Values.image.tag | default .Chart.AppVersion)) -}}
{{- end }}
{{- define "kfactory.imagePullPolicy" -}}
{{- .Values.image.pullPolicy | default "IfNotPresent" -}}
{{- end }}

{{/* The gateway as sessions reach it. The name kfactory-gw is also in the MCP server's list of
     strings that may not be posted to GitHub, so it stays fixed. */}}
{{- define "kfactory.gatewayHost" -}}
kfactory-gw.{{ .Release.Namespace }}.svc.cluster.local
{{- end }}
{{- define "kfactory.gatewayUrl" -}}
http://{{ include "kfactory.gatewayHost" . }}:{{ .Values.gateway.port }}
{{- end }}
{{/* The URL written into the author's submit command. */}}
{{- define "kfactory.sandboxGatewayUrl" -}}
{{- .Values.gateway.url | default (include "kfactory.gatewayUrl" .) -}}
{{- end }}

{{/* The subject prefix of every session's Actor JWT in this namespace. */}}
{{- define "kfactory.subjectPrefix" -}}
actor/{{ .Release.Namespace }}/session-
{{- end }}

{{/* How a route verifies a session's Actor JWT: the issuer's keys are read through a backend
     that trusts Substrate's CA. */}}
{{- define "kfactory.jwtAuthentication" -}}
jwtAuthentication:
  mode: Strict
  providers:
    - issuer: {{ .Values.substrate.issuer }}
      audiences: [{{ .Values.mcpServer.audience }}]
      jwks:
        remote:
          backendRef: {group: agentgateway.dev, kind: AgentgatewayBackend, name: kfactory-substrate-idp}
          jwksPath: {{ .Values.substrate.idp.jwksPath }}
{{- end }}

{{/* The ModelConfig of `model: default`: model.existingModelConfig, or the chart's kfactory-model. */}}
{{- define "kfactory.defaultModelConfig" -}}
{{- .Values.model.existingModelConfig | default "kfactory-model" -}}
{{- end }}

{{/* The security reviewer's ModelConfig, resolved: {modelConfig, existing, provider, name, keyName,
     keyKey, extra}. securityModel.existingModelConfig names an existing one. Otherwise every empty
     field takes the default model's value; with every field empty and model an existing
     ModelConfig, it is that same ModelConfig. */}}
{{- define "kfactory.securityModel" -}}
{{- $d := .Values.model -}}
{{- $s := .Values.securityModel | default dict -}}
{{- $key := $s.apiKeySecret | default dict -}}
{{- $unset := not (or $s.provider $s.name $key.name $key.key $s.extra) -}}
{{- $existing := $s.existingModelConfig | default (ternary $d.existingModelConfig "" $unset) | default "" -}}
{{- $out := dict
      "modelConfig" ($existing | default "kfactory-security-model")
      "existing" (ne $existing "")
      "provider" ($s.provider | default $d.provider)
      "name" ($s.name | default $d.name)
      "keyName" ($key.name | default $d.apiKeySecret.name)
      "keyKey" ($key.key | default $d.apiKeySecret.key)
      "extra" ($s.extra | default $d.extra) -}}
{{- $out | toJson -}}
{{- end }}

{{/* The step models, resolved: a JSON list of {key, modelConfig, existing, provider, name, keyName,
     keyKey, extra, sameProvider, harness, harnessName}, sorted by key. existingModelConfig names an
     existing ModelConfig, which the chart does not create. Otherwise empty provider and name take
     the default model's value; the key and extra do too, but only for the default model's provider.
     harnessName is empty for claude: the step keeps the Harness it had. */}}
{{- define "kfactory.stepModels" -}}
{{- $d := .Values.model -}}
{{- $out := list -}}
{{- range $key, $s := (.Values.stepModels | default dict) -}}
{{- $s = $s | default dict -}}
{{- $k := $s.apiKeySecret | default dict -}}
{{- $provider := $s.provider | default $d.provider -}}
{{- $same := eq $provider $d.provider -}}
{{- $harness := $s.harness | default "claude" -}}
{{- $existing := $s.existingModelConfig | default "" -}}
{{- $out = append $out (dict
      "key" $key
      "modelConfig" ($existing | default (printf "kfactory-model-%s" (replace "/" "-" $key)))
      "existing" (ne $existing "")
      "provider" $provider
      "name" ($s.name | default $d.name)
      "keyName" ($k.name | default (ternary $d.apiKeySecret.name "" $same))
      "keyKey" ($k.key | default (ternary $d.apiKeySecret.key "" $same))
      "extra" ($s.extra | default (ternary $d.extra dict $same))
      "sameProvider" $same
      "harness" $harness
      "harnessName" (ternary "" (printf "kfactory-%s" $harness) (eq $harness "claude"))) -}}
{{- end -}}
{{- $out | toJson -}}
{{- end }}

{{/* KFACTORY_STEP_MODELS: each step's ModelConfig, and its Harness when not claude. */}}
{{- define "kfactory.stepModelsEnv" -}}
{{- $env := dict -}}
{{- range (include "kfactory.stepModels" . | fromJsonArray) -}}
{{- $step := dict "modelConfig" .modelConfig -}}
{{- if .harnessName }}{{ $_ := set $step "harness" .harnessName }}{{ end -}}
{{- $_ := set $env .key $step -}}
{{- end -}}
{{- $env | mustToJson -}}
{{- end }}

{{/* The Harness kinds the step models need besides claude: codex, kagent. */}}
{{- define "kfactory.extraHarnesses" -}}
{{- $out := list -}}
{{- range (include "kfactory.stepModels" . | fromJsonArray) -}}
{{- if ne .harness "claude" }}{{ $out = append $out .harness }}{{ end -}}
{{- end -}}
{{- $out | uniq | sortAlpha | toJson -}}
{{- end }}

{{/* Required values, checked with messages that say what to set. `helm lint` renders with neither
     IsInstall nor IsUpgrade set, so it lints the defaults; `helm install`, `helm upgrade` and
     `helm template` check. */}}
{{- define "kfactory.validate" -}}
{{- if or .Release.IsInstall .Release.IsUpgrade }}
{{- $repos := .Values.github.repositories | default list }}
{{- if or (not (kindIs "slice" $repos)) (not $repos) }}{{ fail "github.repositories is required: the repositories of this install, a list of \"owner/name\"" }}{{ end }}
{{- $owner := "" }}{{- $seen := dict }}
{{- range $repo := $repos }}
{{- if not (regexMatch "^[A-Za-z0-9-]+/[A-Za-z0-9_.-]+$" (toString $repo)) }}{{ fail (printf "github.repositories: %v is not \"owner/name\"" $repo) }}{{ end }}
{{- $o := lower (first (splitList "/" $repo)) }}
{{- if and $owner (ne $o $owner) }}{{ fail "github.repositories: all repositories must have one owner (the Apps' tokens are minted for all of them at once)" }}{{ end }}
{{- $owner = $o }}
{{- if hasKey $seen (lower $repo) }}{{ fail (printf "github.repositories: %s is listed twice" $repo) }}{{ end }}
{{- $_ := set $seen (lower $repo) true }}
{{- end }}
{{- if not .Values.image.repository }}{{ fail "image.repository is required: where the kfactory image is pushed or loaded, for example ghcr.io/<owner>/kfactory/runtime" }}{{ end }}
{{- $gate := .Values.github.apps.gate }}
{{- if and $gate.botLogin (not $gate.appId) }}{{ fail "github.apps.gate.botLogin needs github.apps.gate.appId: set both, or neither for a gate that posts as the author App" }}{{ end }}
{{- if and $gate.appId (not $gate.botLogin) }}{{ fail "github.apps.gate.botLogin is required with github.apps.gate.appId: the gate App's login, \"<app-slug>[bot]\"" }}{{ end }}
{{- range $app := include "kfactory.apps" . | fromJsonArray }}
{{- $a := index $.Values.github.apps $app }}
{{- if not $a.appId }}{{ fail (printf "github.apps.%s.appId is required: the numeric ID of the %s GitHub App" $app $app) }}{{ end }}
{{- if not (regexMatch "^[1-9][0-9]*$" (include "kfactory.plain" $a.appId)) }}{{ fail (printf "github.apps.%s.appId must be a positive whole number in plain digits, for example 1234567: got %q" $app (include "kfactory.plain" $a.appId)) }}{{ end }}
{{- if not (and $a.keySecret $a.keySecret.name $a.keySecret.key) }}{{ fail (printf "github.apps.%s.keySecret needs name and key: the existing Secret with the App's private key" $app) }}{{ end }}
{{- end }}
{{- if not .Values.github.apps.author.botLogin }}{{ fail "github.apps.author.botLogin is required: the author App's login, \"<app-slug>[bot]\"" }}{{ end }}
{{- if not .Values.github.apps.reviewer.botLogin }}{{ fail "github.apps.reviewer.botLogin is required: the reviewer App's login, \"<app-slug>[bot]\"" }}{{ end }}
{{- if not (regexMatch "^([1-9]|1[0-6])$" (toString .Values.controller.issueWorkers)) }}{{ fail "controller.issueWorkers must be between 1 and 16" }}{{ end }}
{{- if not (kindIs "map" .Values.controller.agentTemplates) }}{{ fail "controller.agentTemplates must be a map" }}{{ end }}
{{- range $selector, $name := .Values.controller.agentTemplates }}
{{- if not (regexMatch "^(gate|author|router|reviewer(/([a-z]([a-z0-9-]{0,18}[a-z0-9])?))?)$" $selector) }}{{ fail (printf "invalid controller.agentTemplates selector %s" $selector) }}{{ end }}
{{- if not (and (kindIs "string" $name) (regexMatch "^[a-z0-9]([-a-z0-9]*[a-z0-9])?([.][a-z0-9]([-a-z0-9]*[a-z0-9])?)*$" $name) (le (len $name) 253)) }}{{ fail (printf "invalid AgentTemplate name for %s" $selector) }}{{ end }}
{{- end }}
{{- if not .Values.createModels }}
{{- range $kind := list "gate" "author" "reviewer" }}
{{- if not (index $.Values.controller.agentTemplates $kind) }}{{ fail (printf "createModels=false requires controller.agentTemplates.%s" $kind) }}{{ end }}
{{- end }}
{{- /* The router (model: security), which the starter definition has: the chart cannot see the definition. */}}
{{- if not (or .Values.controller.agentTemplates.router ((.Values.stepModels | default dict).router | default dict).existingModelConfig (include "kfactory.securityModel" . | fromJson).existing) }}{{ fail "createModels=false requires a model for the router: set controller.agentTemplates.router, stepModels.router.existingModelConfig or securityModel.existingModelConfig" }}{{ end }}
{{- else if not (or .Values.model.existingModelConfig .Values.model.name) }}{{ fail "model.name is required: the model the agents use (or model.existingModelConfig, an existing ModelConfig in this namespace)" }}{{ end }}
{{- $nameRe := "^[a-z0-9]([-a-z0-9]*[a-z0-9])?([.][a-z0-9]([-a-z0-9]*[a-z0-9])?)*$" }}
{{- range $field, $name := dict "model" .Values.model.existingModelConfig "securityModel" (.Values.securityModel | default dict).existingModelConfig }}
{{- if and $name (not (and (kindIs "string" $name) (regexMatch $nameRe $name) (le (len $name) 253))) }}{{ fail (printf "invalid %s.existingModelConfig: not a ModelConfig name" $field) }}{{ end }}
{{- end }}
{{- $sec := include "kfactory.securityModel" . | fromJson }}
{{- if and .Values.createModels (not $sec.existing) (not $sec.name) }}{{ fail "securityModel.name is required: model is an existing ModelConfig, so there is no model.name to take (or set securityModel.existingModelConfig)" }}{{ end }}
{{- if not (kindIs "map" (.Values.stepModels | default dict)) }}{{ fail "stepModels must be a map" }}{{ end }}
{{- range $selector, $s := (.Values.stepModels | default dict) }}
{{- if not (regexMatch "^(gate|author|router|reviewer(/([a-z]([a-z0-9-]{0,18}[a-z0-9])?))?)$" $selector) }}{{ fail (printf "invalid stepModels selector %s: use gate, author, router, reviewer or reviewer/<role>" $selector) }}{{ end }}
{{- if not (kindIs "map" ($s | default dict)) }}{{ fail (printf "stepModels.%s must be a map" $selector) }}{{ end }}
{{- $ref := ($s | default dict).existingModelConfig }}
{{- if $ref }}
{{- if not (and (kindIs "string" $ref) (regexMatch $nameRe $ref) (le (len $ref) 253)) }}{{ fail (printf "invalid stepModels.%s.existingModelConfig: not a ModelConfig name" $selector) }}{{ end }}
{{- if or $s.provider $s.name $s.apiKeySecret $s.extra }}{{ fail (printf "stepModels.%s: existingModelConfig names the whole model; drop provider, name, apiKeySecret and extra" $selector) }}{{ end }}
{{- else if not $.Values.createModels }}{{ fail (printf "stepModels.%s needs createModels: true or existingModelConfig; with createModels false the AgentTemplates supply the models" $selector) }}{{ end }}
{{- if index $.Values.controller.agentTemplates $selector }}{{ fail (printf "stepModels.%s: the step is bound to an AgentTemplate (controller.agentTemplates.%s), which supplies its model" $selector $selector) }}{{ end }}
{{- $harness := ($s | default dict).harness | default "claude" }}
{{- if not (has $harness (list "claude" "codex" "kagent")) }}{{ fail (printf "stepModels.%s.harness must be claude, codex or kagent" $selector) }}{{ end }}
{{- if and $.Values.existingHarness (ne $harness "claude") }}{{ fail (printf "stepModels.%s.harness %s needs the chart's own Harnesses: unset existingHarness" $selector $harness) }}{{ end }}
{{- end }}
{{- range (include "kfactory.stepModels" . | fromJsonArray) }}
{{- if .existing }}{{ continue }}{{ end }}
{{- if not .name }}{{ fail (printf "stepModels.%s.name is required: model is an existing ModelConfig, so there is no model.name to take (or set stepModels.%s.existingModelConfig)" .key .key) }}{{ end }}
{{- if not (and .keyName .keyKey) }}{{ fail (printf "stepModels.%s.apiKeySecret needs name and key: provider %s is not model's, so the key is not taken from model" .key .provider) }}{{ end }}
{{- end }}
{{- if not (kindIs "slice" (.Values.tooling.allowedImages | default list)) }}{{ fail "tooling.allowedImages must be a list of image repository prefixes, for example [ghcr.io/example-org]" }}{{ end }}
{{- range (.Values.tooling.allowedImages | default list) }}
{{- if not (and (kindIs "string" .) (regexMatch "^(localhost|[^/@ ]*\\.[^/@ ]*)(:[0-9]+)?(/[^/@ ]+)*/?$" .)) }}{{ fail (printf "tooling.allowedImages: %v is not an image repository prefix such as ghcr.io/example-org" .) }}{{ end }}
{{- end }}
{{- if not .Values.existingHarness }}
{{- if not .Values.substrate.workerPool.image }}{{ fail "substrate.workerPool.image is required: the worker image of your Agent Substrate version" }}{{ end }}
{{- if not .Values.substrate.snapshotLocation }}{{ fail "substrate.snapshotLocation is required, for example s3://<bucket>/kfactory" }}{{ end }}
{{- end }}
{{- range (.Values.merge.autoClasses | default list) }}
{{- if not (has . (list "low" "security-patch" "normal" "sensitive")) }}{{ fail (printf "merge.autoClasses: %q is not a class; use low, security-patch, normal or sensitive" .) }}{{ end }}
{{- end }}
{{- if not (kindIs "bool" .Values.features.enabled) }}{{ fail "features.enabled must be a boolean" }}{{ end }}
{{- if not (and (kindIs "bool" .Values.runs.enabled) (kindIs "bool" .Values.runs.includeTitles)) }}{{ fail "runs.enabled and runs.includeTitles must be booleans" }}{{ end }}
{{- if or (not (regexMatch "^[1-9][0-9]{0,3}$" (toString .Values.runs.retentionDays))) (gt (int .Values.runs.retentionDays) 3650) }}{{ fail "runs.retentionDays must be an integer from 1 to 3650" }}{{ end }}
{{- $hook := .Values.controller.webhook }}
{{- if $hook.enabled }}
{{- if not (and $hook.secret $hook.secret.name $hook.secret.key) }}{{ fail "controller.webhook.secret needs name and key: the existing Secret with the webhook's shared secret" }}{{ end }}
{{- if or (lt (int $hook.port) 1024) (gt (int $hook.port) 65535) }}{{ fail "controller.webhook.port must be between 1024 and 65535: the controller does not run as root" }}{{ end }}
{{- if lt (int $hook.resyncSeconds) 0 }}{{ fail "controller.webhook.resyncSeconds must be 0 (no resync) or more" }}{{ end }}
{{- end }}
{{- if not (has .Values.gateway.serviceType (list "ClusterIP" "NodePort" "LoadBalancer")) }}{{ fail "gateway.serviceType must be ClusterIP, NodePort or LoadBalancer" }}{{ end }}
{{- end }}
{{- end }}

{{/* The GitHub Apps of this install, as a JSON list: the three every install has, and the gate's own when github.apps.gate.appId is set. */}}
{{- define "kfactory.apps" -}}
{{- $apps := list "author" "reviewer" "merger" -}}
{{- if .Values.github.apps.gate.appId }}{{ $apps = append $apps "gate" }}{{ end -}}
{{- $apps | toJson -}}
{{- end }}
