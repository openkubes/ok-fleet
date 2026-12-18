# Port forwarding proposal

**Status** Design for separate owner approval. The Run 4 build retains its read-only request policy.

## Operator workflow

Start from one identified Pod or Service. Present a review showing the canonical context's display label, source file, namespace, resource name and resolved Pod. For Services, show the selected Service port and the resulting Pod port. The operator selects a TCP remote port and a local port, or lets the OS allocate a free local port. An explicit Start action creates the session. Opening a resource or changing a selection has no forwarding side effects.

Bind only to IPv4 loopback in the first implementation. Treat optional IPv6 loopback as a follow-up compatibility choice. Surface the actual bound address and port once ready, including for OS-allocated ports. A local bind conflict fails visibly and releases resources acquired during the start attempt.

For a Pod, bind the operation to the selected object's UID and namespace. For a Service, resolve its selector and port mapping within that namespace and present the concrete Pod before starting. Require an unambiguous supported TCP mapping and a running Pod. Selectorless services, external names, unsupported protocols and unresolved or ambiguous target ports produce an actionable error. If more than one eligible Pod exists, show the choices and retain the selected identity when starting. See Kubernetes' treatment of Pod selection and selectorless Services. [kubectl port-forward](https://kubernetes.io/docs/reference/kubectl/generated/kubectl_port-forward/) · [Services](https://kubernetes.io/docs/concepts/services-networking/service/)

## Ownership and security

Give a separately approved forwarding package a narrow transport interface and a cancellable supervisor. Keep forwarding outside the existing inventory transport and request allowlist. Bind each session to a canonical source, context, source revision, namespace and Pod UID. Keep TLS verification, redirect rejection, origin checks, source-revision checks, isolated credentials and the current unsupported-auth restrictions.

Use Kubernetes server authorization for the selected target and streaming subresource. A Pod workflow typically requires Pod `get` and `create` on `pods/portforward`. Service resolution also needs access to the selected Service and its candidate Pods in that namespace. Verify the exact streaming transport and authorization requirements on supported Kubernetes versions before implementation approval. Keep this permission separate from the viewing role. A forwarded connection can carry application traffic that changes workload data, so identify forwarding separately from the read-only browser. [Kubernetes port-forward authorization](https://kubernetes.io/docs/tasks/access-application-cluster/port-forward-access-application-cluster/)

## Session lifecycle

The overview lists sessions across contexts with cluster, namespace, source resource, resolved Pod, local address, target port and status. An operator can stop a selected session or explicitly stop all sessions. Switching TUI views leaves the forwarding target fixed. Report starting, ready, stopping, stopped and failed states independently.

Cancel pending starts on teardown. Close listeners and streams on stop, exit, relevant source change, Pod replacement or lost connection. Keep cancellation idempotent and avoid automatic reconnection to a different Pod. Releasing the local bind and restoring the test-owned process and listener counts are acceptance conditions.

## Future qualification gate

Require a separate authorization before implementation, prototype traffic or any live validation. Use deterministic fixtures for Pod and Service port mapping, permission denial, partial start rollback, occupied local ports, owner cancellation, duplicate-context isolation, target replacement and cleanup. Live testing would need explicit target and RBAC approval.

## Run 5 implementation record

The owner separately approved implementation and fixture-only qualification. The transport uses the Kubernetes WebSocket tunnel carrying SPDY, with an explicit same-origin Pod subresource request and no protocol fallback. The guard checks the TLS peer, rejects redirects and proxies, and sends credentials from the selected local context only. A server needs the WebSocket streaming capability and authorization for the request. Server compatibility beyond fixtures remains part of owner acceptance. [Kubernetes streaming transition](https://kubernetes.io/blog/2024/08/20/websockets-transition/) · [Pod streaming API](https://kubernetes.io/docs/reference/kubernetes-api/core/pod-v1/)

The review shows both the original resource and the resolved Pod. Start rereads the Pod UID and, for Services, the selector and chosen mapping. Kubernetes streaming addresses the Pod by name, so it has no UID precondition on the upgrade itself. The session stops when its periodic Pod-identity check observes replacement, it detects a source change, authorization is lost, the stream fails or the user closes it. Service candidates are restricted to the bounded namespace inventory. Each listener uses IPv4 loopback, and the manager allows up to eight active forwards.
