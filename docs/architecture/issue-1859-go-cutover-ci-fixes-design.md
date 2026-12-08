---
design: 1
issue: 1859
packages:
  - path: internal/config
    component: configuration
    imports:
      - github.com/OpenRAE/lilrae/internal/canonical
      - github.com/OpenRAE/lilrae/internal/securefile
    test_imports:
      - github.com/google/go-cmp
model_changes: []
---

# Issue #1859: Go cutover check fixes design

This design clears the SonarCloud finding and the weekly integration failures
on `go-cutover`. The front matter of this note is its design record. The
[configuration design](issue-1747-go-config-design.md) applies.

## Decisions

1. **Sonar finding.** The Compose project name corpus test compares
   `err == nil` directly. This removes the variable that go:S8193 reports.
   The test checks the same cases. No package import or model part changes.
2. **Pinned commits.** The integration qualification job fetches the full
   history. The hosted-seat payload tests read three commits that
   `tools/workshop/stage_hosted_seat_payload.py` pins.
3. **Lab network.** The materializer integration test declares a lab network
   and attaches its node to it. The native range policy refuses a node on
   Docker's default bridge, so the test follows the scenario shape.
