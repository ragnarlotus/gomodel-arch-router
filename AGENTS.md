# Repository instructions

- Use feature branches and pull requests; never commit directly to protected main.
- Keep the extension independent of the upstream GoModel source. Prefer its documented public extension API and verify changes against the pinned version.
- Keep implementation, tests, documentation and identifiers in English; do not commit credentials, private deployment addresses, generated binaries or downloaded model assets.
- Preserve the Decisions contract and the deterministic single-route result. Independent predicate scoring is not interchangeable with classification.
- Use small, focused changes. Run the required CI check before proposing merges; do not bypass branch protection.
- Use the official pinned GoModel source and dashboard for full compilation and smoke testing. See README.md.
