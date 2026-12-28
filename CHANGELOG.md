# Changelog

## [0.2.1](https://github.com/petrosxen12/petefs/compare/v0.2.0...v0.2.1) (2026-12-28)


### Bug Fixes

* make the Grafana dashboard readable during short runs ([aa8add4](https://github.com/petrosxen12/petefs/commit/aa8add4e17de76ede3c51381e8e956ba619de907))
* rename the Go module so go install works ([a24221a](https://github.com/petrosxen12/petefs/commit/a24221a014ceff6678e8ff4a24e2af3163850360))
* stop ls crashing the filesystem, and three smaller bugs ([a672056](https://github.com/petrosxen12/petefs/commit/a67205645845a3356b13bee251221e1b14046719))
* stop new files reusing seeded inode numbers ([1bfe8ad](https://github.com/petrosxen12/petefs/commit/1bfe8ad70b20ba756c33577f58d8f530bf9487c9))
* truncate files and stop inode collisions ([4618de4](https://github.com/petrosxen12/petefs/commit/4618de425b0b5246b8bff16437c4c038b2e8d81e))
* truncate files instead of leaving old content behind ([5595d42](https://github.com/petrosxen12/petefs/commit/5595d4200a4892f3b1045e100dad52c907d8844b))
* use microsecond buckets for storage latency ([4713b1b](https://github.com/petrosxen12/petefs/commit/4713b1b048e72907f9d63eebfc9c4cd2daf02e93))


### Performance Improvements

* persist only the bytes that changed ([cd515fb](https://github.com/petrosxen12/petefs/commit/cd515fb2250eda57b3dd267e9def4d6a0929b6bd))

## [0.2.0](https://github.com/petrosxen12/petefs/compare/v0.1.0...v0.2.0) (2026-05-22)


### Features

* add Cobra CLI with --version and env var overrides ([2de1303](https://github.com/petrosxen12/petefs/commit/2de1303973a04c08eaa88d584cea120a8195421b))
* add Cobra CLI with --version flag and env var overrides ([16ec0df](https://github.com/petrosxen12/petefs/commit/16ec0df16015dab35dce329a846a573408eb7797))
* add interactive systems course for PeteFS ([a8c8c8b](https://github.com/petrosxen12/petefs/commit/a8c8c8b467478719b47b12806898584ff353d37d))
* add internal/metadata package with RawNode-based LoadTree ([ccdd18c](https://github.com/petrosxen12/petefs/commit/ccdd18c6449f3d5f57d644ca6023843a2bff5145))
* add internal/observability package with exported loggers, tracers, and metrics ([cf48798](https://github.com/petrosxen12/petefs/commit/cf48798516d7ada6c4db9eebe88f336a517da41d))
* add internal/storage package ([f8a176a](https://github.com/petrosxen12/petefs/commit/f8a176adb34e1907731384cea02b4be9fa5b5d4d))
* add metadata backend scaffold and config ([bc6aca6](https://github.com/petrosxen12/petefs/commit/bc6aca6848a122259ea6c45113916c123e9f53ab))
* add postgres metadata store with schema bootstrap ([a12ccee](https://github.com/petrosxen12/petefs/commit/a12ccee4787c49409f7d83b019bdd8975e6ba6b6))
* add schema and binary versioning with release-please ([6e42b60](https://github.com/petrosxen12/petefs/commit/6e42b6090e31c60bf987cbef9aef2d8977876823))
* add tree.go with buildNodeTree, wireNodeTree, syncInodeCounter ([b6cac22](https://github.com/petrosxen12/petefs/commit/b6cac22b2579956eb04ce2e79b22fbdc14637854))
* Adds storage layer ([8d93119](https://github.com/petrosxen12/petefs/commit/8d93119c917baa78c506e5554d250a2dbea6be3b))
* persist create mkdir and write metadata in postgres mode ([9f64447](https://github.com/petrosxen12/petefs/commit/9f644476993dbfa03d2c26c76265a754a3a7c63f))
* show metadata backend in startup message ([e2d7b10](https://github.com/petrosxen12/petefs/commit/e2d7b10fa4b1e0e0da427fb74391343c05b86165))


### Bug Fixes

* address code review issues in internal/metadata package ([aee3e3a](https://github.com/petrosxen12/petefs/commit/aee3e3a3634ccb89914bac8505e5f187ad8d8326))
* restore viper SetEnvKeyReplacer in observability InitLogger ([2093e7b](https://github.com/petrosxen12/petefs/commit/2093e7bb1d30b6cdd19405509a41e128404b1211))
* show full version string with commit and build date ([70c00bc](https://github.com/petrosxen12/petefs/commit/70c00bcc7b93f699323d54b05185df1702ff3cfa))
* terminate postgres container explicitly before os.Exit in TestMain, split truncateTables statements ([f4666c4](https://github.com/petrosxen12/petefs/commit/f4666c439ca75f78e232dd59185da7a233c0998b))
