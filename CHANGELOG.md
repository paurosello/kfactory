# Changelog

## [0.10.0](https://github.com/paurosello/kfactory/compare/v0.9.0...v0.10.0) (2026-12-24)


### Features

* let code owners decide which issues the factory works on ([#33](https://github.com/paurosello/kfactory/issues/33)) ([858b444](https://github.com/paurosello/kfactory/commit/858b444486a871f4f3248550e3cdbda6b74a1b9d))


### Bug Fixes

* leave changes with incomplete patches to a person, and fix setup, doctor and validate ([#28](https://github.com/paurosello/kfactory/issues/28)) ([c6481d4](https://github.com/paurosello/kfactory/commit/c6481d41ad249a69549e1bafa798f8f16f9c28c1))
* say how to retry the step of a failed Agent ([#29](https://github.com/paurosello/kfactory/issues/29)) ([5416aa7](https://github.com/paurosello/kfactory/commit/5416aa7394f0d34ab46b2733c817081559a09f73))
* update the pull request description, limit who answers the gate, and recover GitHub connections ([#32](https://github.com/paurosello/kfactory/issues/32)) ([98fdfea](https://github.com/paurosello/kfactory/commit/98fdfeacf0b91a8c2324d94fe3288eac858d5682))

## [0.9.0](https://github.com/paurosello/kfactory/compare/v0.8.0...v0.9.0) (2026-12-24)


### Features

* create the GitHub Apps from a local page with kfactory setup ([#25](https://github.com/paurosello/kfactory/issues/25)) ([9008fa4](https://github.com/paurosello/kfactory/commit/9008fa41aa1f3dcde397e423ff1bc7e4736813c8))
* let any risk class merge automatically ([#22](https://github.com/paurosello/kfactory/issues/22)) ([970cc32](https://github.com/paurosello/kfactory/commit/970cc32b8577cf0a2c7ea6bc3f5c933c8611708c))
* let the spec gate comment under its own GitHub App ([#23](https://github.com/paurosello/kfactory/issues/23)) ([cdc9024](https://github.com/paurosello/kfactory/commit/cdc902472b789261ebce60c70fcd36b65ce6e353))

## [0.8.0](https://github.com/paurosello/kfactory/compare/v0.7.0...v0.8.0) (2026-12-22)


### ⚠ BREAKING CHANGES

* streamline Studio, onboarding and MCP review inputs ([#19](https://github.com/paurosello/kfactory/issues/19))
* the kfactory tui subcommand is removed. Use kfactory web, or kubectl get kfactoryruns for text output.
* remove preview deployments ([#16](https://github.com/paurosello/kfactory/issues/16))

### Features

* add kfactory Studio and build features from sub-issues ([#18](https://github.com/paurosello/kfactory/issues/18)) ([b430840](https://github.com/paurosello/kfactory/commit/b430840c796da3de07e44bb1e5e645c73e84def6))
* log webhook passes and name the repository in multi-repo logs ([#10](https://github.com/paurosello/kfactory/issues/10)) ([3d64b4c](https://github.com/paurosello/kfactory/commit/3d64b4cd63bf4803493fa64d448a28c665c31072))
* remove preview deployments ([#16](https://github.com/paurosello/kfactory/issues/16)) ([f2cf26f](https://github.com/paurosello/kfactory/commit/f2cf26f00fc35ccb99a8f1452af1179f87015d95))
* remove the terminal UI (kfactory tui) ([#17](https://github.com/paurosello/kfactory/issues/17)) ([0bce2d5](https://github.com/paurosello/kfactory/commit/0bce2d5ace4570cfd7f947912e7ac428e962e507))


### Bug Fixes

* accept GitHub App IDs written without quotes in the Helm values ([#13](https://github.com/paurosello/kfactory/issues/13)) ([9bd4e84](https://github.com/paurosello/kfactory/commit/9bd4e84c19ab99a6208d73610e4deccb04a05070))
* keep running turns through a short kagent, GitHub or Kubernetes outage ([#11](https://github.com/paurosello/kfactory/issues/11)) ([ca4ccda](https://github.com/paurosello/kfactory/commit/ca4ccda5f2a7993b1f514e65a2c60ce8bfabe06c))
* keep unreviewed heads off the preview cluster during an author round ([#5](https://github.com/paurosello/kfactory/issues/5)) ([a5ec09c](https://github.com/paurosello/kfactory/commit/a5ec09c30c5e9f47dc7018244aced3bec1f44a29))
* read a person's answer to the gate when another bot comments after it ([#12](https://github.com/paurosello/kfactory/issues/12)) ([579f31c](https://github.com/paurosello/kfactory/commit/579f31c91171c7b42e909fc65f9503b6cf033553))
* refuse to render the charts without Substrate's CA, as in Argo CD ([#14](https://github.com/paurosello/kfactory/issues/14)) ([228ceda](https://github.com/paurosello/kfactory/commit/228cedaaa2c82708b2b95f642f947d134d9bb80a))
* stop treating a skipped required check as passed ([#15](https://github.com/paurosello/kfactory/issues/15)) ([29a8345](https://github.com/paurosello/kfactory/commit/29a834511095a5a61f1165a215315e0196ebbfaa))


### Code Refactoring

* streamline Studio, onboarding and MCP review inputs ([#19](https://github.com/paurosello/kfactory/issues/19)) ([29a367f](https://github.com/paurosello/kfactory/commit/29a367fb10d80d4b6b907c93b652fec7150e56da))

## [0.7.0](https://github.com/paurosello/kfactory/compare/v0.6.0...v0.7.0) (2026-12-21)


### Features

* turn labelled GitHub issues into reviewed pull requests on Kubernetes ([7de3f42](https://github.com/paurosello/kfactory/commit/7de3f4238ee9728d0553b02d55702765a3d08483))
