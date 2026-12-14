# hasync

Declaratively reconcile Home Assistant `.storage` settings via the live WebSocket and REST APIs.

## Scope (v0.1)

- **Assist pipelines:** create and update pipelines (`assist_pipeline/pipeline/list`, `create`, `update`) and set `preferred_pipeline` (`assist_pipeline/pipeline/set_preferred`).
- **Conversation exposures:** set `should_expose` per entity (`homeassistant/expose_entity`).
- **Entity aliases:** reconcile per-entity `aliases` (`config/entity_registry/update`).
- **Dead entity cleanup (opt-in):** optionally remove `restored: true` entities matching configured platforms or `entity_id` patterns (`config/entity_registry/remove`) when `--prune` is enabled.

## Usage

`hasync` defaults to dry-run mode and prints planned changes. Pass `-u` / `--update` (or `--apply`) to apply changes.

```sh
# Dry-run with diff output
hasync --config /etc/hasync/config.yaml --env-file ~/.config/homeassistant/env --diff

# Apply changes
hasync --config /etc/hasync/config.yaml --env-file ~/.config/homeassistant/env -u

# Also remove dead restored: true entities matching cleanup rules
hasync --config /etc/hasync/config.yaml -u --prune
```

Environment variables (`HASS_URL`, `HASS_TOKEN`) are read from the process environment first, falling back to `--env-file` (default `/config/gofig/secrets/hass.env`).

## License

BSD 2-Clause License — see [LICENSE](LICENSE).
