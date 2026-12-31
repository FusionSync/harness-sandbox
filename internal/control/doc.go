// Package control is the root of harness-control internals (Stage 3).
//
// Layering (lower layers MUST NOT import higher layers):
//
//	L5  api, compat                         northbound HTTP routers
//	L4  wake                                Click-to-Wake (implements signal.Interceptor)
//	L3  signal, scheduler, autoscale,       signaling hub, sandbox placement,
//	    webhook                             watermark scaling, outbound events
//	L2  mesh, ice, grant                    node registry, TURN/Relay creds, share grants
//	L1  config, auth, lease                 leaves
//	L0  internal/pkg/**, pkg/sdk/**
//	--  persist/{memory,postgres,redis}     adapters implementing domain Repository ports
//	                                        (may import domains; nothing imports adapters except cmd)
//
// Red lines:
//   - MUST NOT import internal/supervisor/** — talk to supervisors only via
//     pkg/sdk/supervisorv1.Client.
//   - Stateless: all durable state behind Repository ports; any replica can serve any request.
//   - No upstream business-platform concepts: identities enter only via auth.Provider,
//     intents via /v1/intents, outbound events via webhook.
package control
