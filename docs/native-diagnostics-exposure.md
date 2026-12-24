# Native diagnostics exposure

## WP11 reference

WP11 qualifies one exact Shared diagnostics profile and retains the Kind profile. The Shared profile requires absolute paths to an owner-private PEM client certificate and matching private key. Use a protected directory and files with mode 0600. Keep the private key on the pilot device and send only a CSR to the approved issuer. Issue one short-lived device certificate with the client-authentication EKU under a dedicated client trust anchor. For the pilot, cover the 60-minute interactive session with a bounded issuance window and enough time to finish the approved evaluation. There is no automatic certificate issuance or renewal in OK2. Rotate through the same protected process and start a fresh OK2 session to load the new files.

The device key is used only in the Shared diagnostics TLS transport. The OIDC token endpoint, browser flow and Kubernetes clients use their existing transports. The TLS endpoint verifies the device certificate. Keycloak OIDC and the facade independently authorize the user, operation and target. The device certificate does not carry an OIDC session, model-release grant or workload authorization.

The reference uses Traefik for mutual TLS on the exact diagnostics SNI. Its separate upstream connection verifies the facade's server certificate against the explicit backend trust bundle and Service DNS name. Backend access is confined to the authorized gateway workload and native listener. Keep direct access and secondary routes closed. Leave the existing Console listener, Keycloak routes, shared network and model-release policy in place.

Certificate validity is checked at TLS handshake. An established connection can outlive certificate expiry or removal from issuance records. Disable edge TLS session tickets for the pilot and verify behavior during rotation and emergency shutdown. In a compromise, withdraw the diagnostic route or the dedicated client trust anchor, revoke the diagnostic OIDC session and close or drain the approved route's active connections. A previously admitted operation may run within its existing server deadline. Verify the effect on new, held and in-flight requests. Avoid a shared ingress restart or realm-wide logout. Client cancellation and late-result suppression remain session bound. Anthropic-side compute cancellation remains unconfirmed.

## Portable product direction

Future administrator-provisioned profiles should bind an approved exact diagnostics HTTPS origin, exact OIDC issuer and client, separate explicit trust anchors, credential source and allowed fleet target bindings. Trust comes from an administrator-controlled provisioning decision and approved configuration source. User-editable endpoints, wildcard hostnames, trust inherited from arbitrary local roots, issuer discovery that changes the approved issuer, and insecure TLS fallbacks cannot expand the authorization boundary. WP11 retains the existing exact-pair allowlist; it does not implement that future provisioning mechanism.

Keep the transport and security contracts independent of the gateway. Future Helm exposure profiles:

| Profile | Exposure contract |
| --- | --- |
| `disabled` | Default closed native exposure. No native route or gateway peer is admitted. |
| `traefik` | WP11 reference. Diagnostic-only frontend mTLS, verified backend TLS and native-listener policy. |
| `gateway-api` | Future managed option using a qualified Gateway API controller and supported frontend client authentication and backend TLS policy. Scope both to the diagnostics exposure. |
| `external` | A customer-managed gateway with the same verified frontend and backend behavior. Grant backend ingress only from its approved identity once equivalence is demonstrated. |

Consider Traefik, Cilium Gateway API, Envoy Gateway and customer-managed implementations independently. Qualify the exact controller and API versions for frontend client-certificate validation, backend CA and DNS verification, and direct-path denial. Gateway API frontend client validation is an Extended support feature and its Gateway or port scope must be considered when protecting shared listeners. A backend TLS policy alone does not establish frontend mTLS. [Gateway API TLS](https://gateway-api.sigs.k8s.io/guides/user-guides/tls/) · [BackendTLSPolicy](https://gateway-api.sigs.k8s.io/reference/api-types/policy/backendtlspolicy/) · [Traefik Gateway API](https://doc.traefik.io/traefik/reference/dynamic-configuration/kubernetes-gateway/) · [Cilium Gateway API](https://docs.cilium.io/en/stable/network/servicemesh/gateway-api/gateway-api/) · [Envoy Gateway TLS policy](https://gateway.envoyproxy.io/docs/concepts/gateway_api_extensions/client-traffic-policy/)

Classic Ingress and Gateway API can coexist. Only one native exposure is enabled by default. If a staged migration needs overlap, require equivalent frontend mTLS and verified backend TLS on every route before opening it. Keep the native listener separate from Console, bound by policy to the approved gateway workloads, and prevent generic Ingress, NodePort, cross-namespace route attachment or direct Service access from becoming an alternate path. Control route-write permissions and test mismatched SNI, HTTP Host and gateway routing before cutover. No gateway migration is part of WP11.
