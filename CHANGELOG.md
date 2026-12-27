# Changelog

## [0.7.1](https://github.com/dowhaus/hasync/compare/v0.7.0...v0.7.1) (2026-12-27)


### Bug Fixes

* expand env vars in integration, ignore, and subentry titles ([#25](https://github.com/dowhaus/hasync/issues/25)) ([7282e25](https://github.com/dowhaus/hasync/commit/7282e25b75ef469bc849a7eed2a318c765a8aa2a))

## [0.7.0](https://github.com/dowhaus/hasync/compare/v0.6.0...v0.7.0) (2026-12-27)


### Features

* add discovered flow ignores and unmanaged integration reporting ([#23](https://github.com/dowhaus/hasync/issues/23)) ([2f5b7ac](https://github.com/dowhaus/hasync/commit/2f5b7ac463953bf63f346e74402eeba4d26ccb7d))

## [0.6.0](https://github.com/dowhaus/hasync/compare/v0.5.1...v0.6.0) (2026-12-27)


### Features

* support multi-step integration config flows ([#21](https://github.com/dowhaus/hasync/issues/21)) ([0d77fa6](https://github.com/dowhaus/hasync/commit/0d77fa6fd65d2a8e02640b084c217a8f6280fafb))

## [0.5.1](https://github.com/dowhaus/hasync/compare/v0.5.0...v0.5.1) (2026-12-27)


### Bug Fixes

* make integration reconfigure idempotent and verify abort reason ([#19](https://github.com/dowhaus/hasync/issues/19)) ([e60452b](https://github.com/dowhaus/hasync/commit/e60452b3cdb9c725f98edece1f1523eb11d170a3))

## [0.5.0](https://github.com/dowhaus/hasync/compare/v0.4.0...v0.5.0) (2026-12-27)


### Features

* expand env vars in integration data and support reconfigure flow ([#17](https://github.com/dowhaus/hasync/issues/17)) ([b3a0cb2](https://github.com/dowhaus/hasync/commit/b3a0cb2d2173fd47563ec93aba1cdb60cfb74b1e))

## [0.4.0](https://github.com/dowhaus/hasync/compare/v0.3.3...v0.4.0) (2026-12-26)


### Features

* **syncer:** record itemized drift and change lines in run summary ([#15](https://github.com/dowhaus/hasync/issues/15)) ([5e2a628](https://github.com/dowhaus/hasync/commit/5e2a628b64ee22aae2ffdb6a2164ee22353c7d04))

## [0.3.3](https://github.com/dowhaus/hasync/compare/v0.3.2...v0.3.3) (2026-12-20)


### Bug Fixes

* **deps:** update module github.com/coder/websocket to v1.8.17 ([#13](https://github.com/dowhaus/hasync/issues/13)) ([91db4cc](https://github.com/dowhaus/hasync/commit/91db4cc4f233b2f245df1c1cc6672be352caa071))

## [0.3.2](https://github.com/dowhaus/hasync/compare/v0.3.1...v0.3.2) (2026-12-20)


### Bug Fixes

* **smtp:** search /config/gofig/secrets and /config/gofig for smtp_config.json ([#11](https://github.com/dowhaus/hasync/issues/11)) ([0e5312d](https://github.com/dowhaus/hasync/commit/0e5312dcab0472b8df2db0c0be53d766363d7a4a))

## [0.3.1](https://github.com/dowhaus/hasync/compare/v0.3.0...v0.3.1) (2026-12-16)


### Bug Fixes

* **syncer:** fetch entity aliases via config/entity_registry/get ([#9](https://github.com/dowhaus/hasync/issues/9)) ([b90b465](https://github.com/dowhaus/hasync/commit/b90b465530656da4be774a250adad77a10bedf98))

## [0.3.0](https://github.com/dowhaus/hasync/compare/v0.2.0...v0.3.0) (2026-12-16)


### Features

* add declarative entity/device area reconciliation ([#7](https://github.com/dowhaus/hasync/issues/7)) ([e974a87](https://github.com/dowhaus/hasync/commit/e974a87da4328911768faac8be71aa4e3a83b760))

## [0.2.0](https://github.com/dowhaus/hasync/compare/v0.1.0...v0.2.0) (2026-12-16)


### Features

* add integrations and subentries reconciliation via HA flows ([#5](https://github.com/dowhaus/hasync/issues/5)) ([34fc347](https://github.com/dowhaus/hasync/commit/34fc3471ac066a16e2cca2c8851ffd25d9db1604))

## 0.1.0 (2026-12-14)


### Features

* initial hasync implementation ([e0c7344](https://github.com/dowhaus/hasync/commit/e0c73443e48b3949a750613fbcddf17826233edb))


### Bug Fixes

* remove nil context in ha client test ([#3](https://github.com/dowhaus/hasync/issues/3)) ([5570938](https://github.com/dowhaus/hasync/commit/5570938c7c68d9c04b4a8057772e649b0e8e8664))
