# Fleet resources and console API

The unreleased extension now names the optional disk percentage diskPct, consistent with cpuPct and memPct. The v1 challenge header is unchanged. The sender includes resources only when the controller advertises Marmot-Fleet-Metrics v1. Without that header the signed message retains its original field order and omits the entire resources field. The original controller rejects unknown fields. No TOML change is required. After a decrease of either traffic counter, both directions start from the newly received baseline. Stale reports provide no current rate.

The full overlay uses backend/api/openapi.yaml including console paths. The core-only overlay keeps the core API without the extension. These overlays are alternatives.