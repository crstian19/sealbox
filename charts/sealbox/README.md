# sealbox Helm Chart

Helm chart for sealbox — self-hosted secret sharing with end-to-end encryption.

## Prerequisites

- Helm 3.8+
- Kubernetes 1.26+
- A Valkey instance or the bundled Valkey StatefulSet (enabled by default)

## Installation

```bash
helm install sealbox charts/sealbox
```

## Configuration

The following table lists the configurable parameters.

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| nameOverride | string | `""` | Override the chart name used in resource names. |
| fullnameOverride | string | `""` | Override the full resource name. |
| image.repository | string | `ghcr.io/crstian19/sealbox` | Container image repository. |
| image.tag | string | `""` | Image tag. Defaults to the chart's appVersion. |
| image.digest | string | `""` | Image digest (sha256:...). When set, the tag is ignored. |
| pullPolicy | string | `IfNotPresent` | Image pull policy. |
| imagePullSecrets | list | `[]` | Secrets for private registries. |
| replicas | int | `1` | Number of sealbox replicas. |
| config.logLevel | string | `info` | Log level: debug, info, warn or error. |
| config.shutdownDrain | string | `5s` | How long /readyz answers 503 before the listeners close. |
| config.maxTextBytes | int | `65536` | Maximum plaintext text size in bytes. |
| config.defaultViews | int | `1` | Default view count for new secrets. |
| config.maxViews | int | `100` | Maximum view count for new secrets. |
| config.defaultExpiry | string | `24h` | Default secret lifetime. |
| config.maxExpiry | string | `168h` | Maximum secret lifetime. |
| config.maxFailedAttempts | int | `0` | Failed read attempts before burn (0 disables). |
| valkey.bundled.enabled | bool | `true` | Bundled Valkey StatefulSet. |
| valkey.bundled.image.repository | string | `valkey/valkey` | Valkey image repository. |
| valkey.bundled.image.tag | string | `9.1` | Valkey image tag. |
| valkey.bundled.image.digest | string | `sha256:27dd9c...` | Valkey image digest. |
| valkey.bundled.replicas | int | `1` | Valkey replicas (single expected). |
| valkey.bundled.password | string | `""` | Valkey password (generated if empty). |
| valkey.bundled.persistence.enabled | bool | `false` | Persist Valkey data on a PVC. |
| valkey.bundled.persistence.size | string | `1Gi` | PVC storage request. |
| valkey.bundled.persistence.storageClass | string | `""` | Storage class for PVC. |
| valkey.existingSecret | string | `""` | Existing Secret holding the Valkey URL. |
| valkey.urlKey | string | `url` | Key inside the existing Secret that holds the URL. |
| service.type | string | `ClusterIP` | Main HTTP service type. |
| service.port | int | `8080` | Main service port. |
| service.annotations | object | `{}` | Annotations for the main HTTP service. |
| metrics.enabled | bool | `true` | Create a separate Service for /metrics. |
| metrics.port | int | `9090` | Metrics listener port. |
| metrics.annotations | object | `{}` | Annotations for the metrics service. |
| serviceMonitor.enabled | bool | `false` | Create a Prometheus Operator ServiceMonitor. |
| serviceMonitor.namespace | string | `""` | Namespace where Prometheus lives. |
| serviceMonitor.interval | string | `30s` | Scrape interval. |
| serviceMonitor.labels | object | `{}` | Labels for the ServiceMonitor. |
| ingress.enabled | bool | `false` | Create an Ingress. |
| ingress.className | string | `""` | Ingress class name. |
| ingress.hosts | list | `[]` | Host rules. |
| ingress.annotations | object | `{}` | Extra annotations. |
| ingress.tls | list | `[]` | TLS block. |
| gatewayRoute.enabled | bool | `false` | Create a Gateway API HTTPRoute. |
| gatewayRoute.parentRefs | list | `[]` | Parent refs. |
| gatewayRoute.hostnames | list | `[]` | Hostnames. |
| gatewayRoute.annotations | object | `{}` | Annotations. |
| networkPolicy.enabled | bool | `false` | Create NetworkPolicy objects. |
| networkPolicy.metricsNamespace | string | `""` | Namespace allowed to scrape /metrics. |
| networkPolicy.ingressSelector | object | `{}` | Extra podSelector labels for ingress rule. |
| podDisruptionBudget.minAvailable | int | `null` | Minimum available replicas. |
| podDisruptionBudget.maxUnavailable | int | `1` | Maximum unavailable replicas. |
| nodeSelector | object | `{}` | Node selector. |
| tolerations | list | `[]` | Tolerations. |
| affinity | object | `{}` | Affinity rules. |
| resources.requests.cpu | string | `100m` | CPU request. |
| resources.requests.memory | string | `128Mi` | Memory request. |
| resources.limits.memory | string | `512Mi` | Memory limit (used for GOMEMLIMIT). |
| podAnnotations | object | `{}` | Annotations for the pod. |
| podSecurityContext | object | see values.yaml | Pod security context. |
| securityContext | object | see values.yaml | Container security context. |
| serviceAccount.create | bool | `true` | Create a ServiceAccount. |
| serviceAccount.name | string | `""` | ServiceAccount name. |
| serviceAccount.annotations | object | `{}` | ServiceAccount annotations. |

## Valkey

By default a bundled Valkey StatefulSet is deployed. Set `valkey.bundled.enabled=false` and provide an existing Secret with `valkey.existingSecret` to use an external Valkey instance.

The password for the bundled Valkey is generated on first install and kept stable across upgrades using the `lookup` Helm function.

## Security

- Runs as user 65532 (nonroot)
- `readOnlyRootFilesystem: true`
- Drops all capabilities
- `allowPrivilegeEscalation: false`
- seccomp RuntimeDefault
- `automountServiceAccountToken: false`