package kgwbundle

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// podYAML is one proxy Pod as the writer lists it in pods.yaml, with status.
const podYAML = `- apiVersion: v1
  kind: Pod
  metadata:
    annotations:
      gateway.kgateway.dev/gateway-full-name: http
      prometheus.io/path: /metrics
      prometheus.io/port: "9091"
      prometheus.io/scrape: "true"
    creationTimestamp: "2026-11-30T10:44:15Z"
    generateName: http-7c9d8f6b5-
    labels:
      app.kubernetes.io/component: proxy
      app.kubernetes.io/instance: http
      app.kubernetes.io/name: http
      gateway.networking.k8s.io/gateway-name: http
      kgateway: kube-gateway
      pod-template-hash: 7c9d8f6b5
    name: http-7c9d8f6b5-%06d
    namespace: kgateway-system
    ownerReferences:
    - apiVersion: apps/v1
      blockOwnerDeletion: true
      controller: true
      kind: ReplicaSet
      name: http-7c9d8f6b5
      uid: 0a1b2c3d-4e5f-6071-8293-a4b5c6d7e8f9
    resourceVersion: "297"
    uid: f8332bf5-053b-4990-adf4-b4b4f8e594b3
  spec:
    containers:
    - args:
      - --disable-hot-restart
      - --service-node
      - $(POD_NAME).$(POD_NAMESPACE)
      env:
      - name: POD_NAME
        valueFrom:
          fieldRef:
            apiVersion: v1
            fieldPath: metadata.name
      - name: POD_NAMESPACE
        valueFrom:
          fieldRef:
            apiVersion: v1
            fieldPath: metadata.namespace
      image: cr.kgateway.dev/kgateway-dev/envoy-wrapper:v2.5.0
      imagePullPolicy: IfNotPresent
      name: kgateway-proxy
      ports:
      - containerPort: 8080
        name: http
        protocol: TCP
      - containerPort: 9091
        name: metrics
        protocol: TCP
      readinessProbe:
        failureThreshold: 3
        httpGet:
          path: /ready
          port: 8082
          scheme: HTTP
        periodSeconds: 10
        successThreshold: 1
        timeoutSeconds: 2
      resources:
        limits:
          cpu: "2"
          memory: 1Gi
        requests:
          cpu: 100m
          memory: 128Mi
      securityContext:
        allowPrivilegeEscalation: false
        capabilities:
          drop:
          - ALL
        readOnlyRootFilesystem: true
        runAsNonRoot: true
        runAsUser: 10101
      terminationMessagePath: /dev/termination-log
      terminationMessagePolicy: File
      volumeMounts:
      - mountPath: /etc/envoy
        name: envoy-config
      - mountPath: /var/run/secrets/kubernetes.io/serviceaccount
        name: kube-api-access-abcde
        readOnly: true
    dnsPolicy: ClusterFirst
    enableServiceLinks: true
    nodeName: worker-%03d
    preemptionPolicy: PreemptLowerPriority
    priority: 0
    restartPolicy: Always
    schedulerName: default-scheduler
    securityContext: {}
    serviceAccount: http
    serviceAccountName: http
    terminationGracePeriodSeconds: 30
    tolerations:
    - effect: NoExecute
      key: node.kubernetes.io/not-ready
      operator: Exists
      tolerationSeconds: 300
    - effect: NoExecute
      key: node.kubernetes.io/unreachable
      operator: Exists
      tolerationSeconds: 300
    volumes:
    - configMap:
        defaultMode: 420
        name: http
      name: envoy-config
    - name: kube-api-access-abcde
      projected:
        defaultMode: 420
        sources:
        - serviceAccountToken:
            expirationSeconds: 3607
            path: token
  status:
    conditions:
    - lastProbeTime: null
      lastTransitionTime: "2026-11-30T10:44:16Z"
      status: "True"
      type: Ready
    - lastProbeTime: null
      lastTransitionTime: "2026-11-30T10:44:15Z"
      status: "True"
      type: PodScheduled
    containerStatuses:
    - containerID: containerd://5f1e2d3c4b5a69788796a5b4c3d2e1f00f1e2d3c4b5a69788796a5b4c3d2e1f0
      image: cr.kgateway.dev/kgateway-dev/envoy-wrapper:v2.5.0
      imageID: cr.kgateway.dev/kgateway-dev/envoy-wrapper@sha256:0f1e2d3c4b5a69788796a5b4c3d2e1f00f1e2d3c4b5a69788796a5b4c3d2e1f
      lastState: {}
      name: kgateway-proxy
      ready: true
      restartCount: 0
      started: true
      state:
        running:
          startedAt: "2026-11-30T10:44:16Z"
    hostIP: 10.0.0.%d
    phase: Running
    podIP: 10.244.%d.%d
    podIPs:
    - ip: 10.244.%d.%d
    qosClass: Burstable
    startTime: "2026-11-30T10:44:15Z"
`

// eventYAML is one Event as the writer lists it in events.yaml: short fields.
const eventYAML = `- apiVersion: v1
  count: 1
  eventTime: null
  firstTimestamp: "2026-11-30T10:44:15Z"
  involvedObject:
    apiVersion: v1
    kind: Pod
    name: http-%06d
    namespace: kgateway-system
    resourceVersion: "297"
    uid: f8332bf5-053b-4990-adf4-b4b4f8e594b3
  kind: Event
  lastTimestamp: "2026-11-30T10:44:15Z"
  message: Started container kgateway-proxy
  metadata:
    creationTimestamp: "2026-11-30T10:44:15Z"
    name: http-%06d.187a
    namespace: kgateway-system
    resourceVersion: "301"
    uid: 1a2b3c4d-5e6f-7081-9293-a4b5c6d7e8f9
  reason: Started
  reportingComponent: kubelet
  reportingInstance: worker-001
  source:
    component: kubelet
    host: worker-001
  type: Normal
`

// certJSON is one certificate entry as Envoy's /certs returns it.
const certJSON = `{"ca_cert":[],"cert_chain":[{"path":"<inline>","serial_number":"%06x","subject_alt_names":[{"dns":"svc-%d.ns.svc.cluster.local"}],"days_until_expiration":"89","valid_from":"2026-11-30T10:44:15Z","expiration_time":"2027-02-28T10:44:15Z"}]}`

// fill repeats entry, formatted with its index, up to size bytes.
func fill(prefix, entry, suffix string, size int, args func(i int) []any) []byte {
	var b strings.Builder
	b.WriteString(prefix)
	for i := 0; b.Len() < size-len(suffix)-len(entry)-64; i++ {
		fmt.Fprintf(&b, entry, args(i)...)
	}
	b.WriteString(suffix)
	return []byte(b.String())
}

// TestWriterPayloadsFitLimits decodes writer-shaped payloads under the
// default limits, and logs what they cost: Pod and Event lists of 11Mi, about
// the most the YAML node budget admits, and certs.json at the writer's 16Mi cap.
// A 16Mi Pod or Event list is over the YAML budget.
func TestWriterPayloadsFitLimits(t *testing.T) {
	if testing.Short() {
		t.Skip("decodes 16Mi documents")
	}
	const yamlSize, size = 11 << 20, 16 << 20
	pods := fill("apiVersion: v1\nitems:\n", podYAML, "kind: List\nmetadata: {}\n", yamlSize, podArgs)
	events := fill("apiVersion: v1\nitems:\n", eventYAML, "kind: List\nmetadata: {}\n", yamlSize, func(i int) []any { return []any{i, i} })
	certs := fill(`{"certificates":[`, certJSON+",", `{}]}`, size, func(i int) []any { return []any{i, i} })
	var x any
	wantErr(t, DecodeYAML(fill("apiVersion: v1\nitems:\n", podYAML, "kind: List\nmetadata: {}\n", size, podArgs), &x, DefaultYAMLLimits), ErrTooManyNodes)
	for _, tc := range []struct {
		name string
		data []byte
		yaml bool
	}{{"pods.yaml", pods, true}, {"events.yaml", events, true}, {"certs.json", certs, false}} {
		t.Run(tc.name, func(t *testing.T) {
			var v any
			var err error
			start := time.Now()
			a := allocated(func() {
				if tc.yaml {
					err = DecodeYAML(tc.data, &v, DefaultYAMLLimits)
				} else {
					err = DecodeJSON(tc.data, &v, DefaultJSONLimits)
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			est, nodes := int64(0), int64(0)
			if tc.yaml {
				est, nodes = yamlEstimate(tc.data), parsedNodes(tc.data)
			} else {
				nodes = jsonNodes(tc.data)
			}
			t.Logf("%d bytes: estimate %d, nodes %d, %v, %d MiB allocated", len(tc.data), est, nodes, time.Since(start).Round(time.Millisecond), a>>20)
		})
	}
}

// jsonNodes counts the nodes scanJSON counts.
func jsonNodes(data []byte) int64 {
	lo, hi := int64(0), int64(1)<<40
	for lo < hi {
		mid := (lo + hi) / 2
		if scanJSON(data, DecodeLimits{MaxDepth: 1 << 20, MaxNodes: mid}) == nil {
			hi = mid
		} else {
			lo = mid + 1
		}
	}
	return lo
}

// TestWideMappingsCost decodes the most keys the estimate lets through, in
// mappings of MaxMappingKeys keys each: the decoder's pairwise key checks
// cost the width times the key count.
func TestWideMappingsCost(t *testing.T) {
	if testing.Short() {
		t.Skip("decodes a large document")
	}
	w := DefaultYAMLLimits.MaxMappingKeys
	var b strings.Builder
	for m := 0; yamlEstimate([]byte(b.String())) < DefaultYAMLLimits.MaxNodes-int64(4*w); m++ {
		fmt.Fprintf(&b, "m%d:\n", m)
		for k := range w {
			fmt.Fprintf(&b, "  k%d: v\n", k)
		}
	}
	data := []byte(b.String())
	var v any
	var err error
	start := time.Now()
	a := allocated(func() { err = DecodeYAML(data, &v, DefaultYAMLLimits) })
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d bytes, estimate %d, nodes %d: %v, %d MiB allocated", len(data), yamlEstimate(data), parsedNodes(data), time.Since(start).Round(time.Millisecond), a>>20)
}
