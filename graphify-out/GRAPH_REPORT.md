# Graph Report - solace-ibmmq-connector-helper  (2026-12-13)

## Corpus Check
- 157 files · ~456,000 words
- Verdict: corpus is large enough that graph structure adds value.
- Unclassified: 10 file(s) not represented in the graph (top: (none) 4, .list 3, .graphify-bak 1)

## Summary
- 3086 nodes · 11769 edges · 157 communities (139 shown, 18 thin omitted)
- Extraction: 85% EXTRACTED · 15% INFERRED · 0% AMBIGUOUS · INFERRED: 1747 edges (avg confidence: 0.85)
- Token cost: 17,692 input · 1,241 output

## Graph Freshness
- Built from commit: `78f2bf4b`
- Run `git rev-parse HEAD` and compare to check if the graph is stale.
- Run `graphify update .` after code changes (no API cost).

## Community Hubs (Navigation)
- main.go
- .collectKubernetes
- validate_extra_test.go
- dockergen_test.go
- Validate
- runner.go
- checkExtraKeys
- solmq-conn-util test catalogue
- Bash Dev Script Tasks
- PowerShell Dev Script Tasks
- wf
- TestGoldenKubernetesNoSecrets
- completion.go
- testing.T
- deref
- completion_test.go
- Cred
- removeNamespace
- crypto/x509.Certificate
- runAction
- Cmd
- Go Module Definition
- runner_test.go
- RenderQuadlet
- attachRunner
- issueWith
- .stop
- Defaults
- run
- 4. Workflow files
- statusreport.go
- deploy_test.go
- Graphify Project Guidance
- Consolidate Package
- Deploy Package
- Gen Package
- Render Package
- Scan Package
- Spec Package
- TLS Package
- Validate Package
- Golden Application YAML
- Runner
- storebuild_test.go
- testcatalog_test.go
- libs_test.go
- with
- Kubernetes
- Command Reference Details
- Golden Bash Completion
- Model
- validate.go
- Application
- instanceSession
- certfixture.go
- renderCommandsDoc
- verbUsage
- maven_test.go
- write
- decodeCreate
- sinceFlag
- parse_test.go
- libs/image_test.go
- Resolver
- CA
- ScriptInstalled
- gen.Resolver
- time.Time
- statusreport/render.go
- statusreport/render_test.go
- mq
- solmq-conn-util configuration reference
- scan_test.go
- podmanDeploy
- Writer
- support_test.go
- libs/image.go
- Build
- runner_test.go
- createdStoreDockerSpec
- .step
- maven.go
- jks.go
- solmq-conn-util operations reference
- libs.go
- TestSelectsStores
- .name
- solaceSide
- runAsOf
- SolaceProps
- env.yaml
- Expand
- FormatScalar
- solmq-conn-util design notes
- repeatableName
- main_test.go
- tailFlag
- TestDownloadSetMapMatchesModel
- mq
- env
- binaries
- stores
- RunAsID
- .add
- Getting started with solmq-conn-util
- yw
- solmq-conn-util troubleshooting
- jobs
- mq
- javaCtx
- resolveInstanceSession
- GeneratePodman
- buildLeaderElection
- defsWithStores
- 7. status
- image
- Env
- solmq-conn-util abbreviations
- solmq-conn-util command reference
- filenameFromEscapedPath
- LogsArgv
- auto-complete
- tag.yml
- solace
- solmq-conn-util -- Solace IBM MQ Connector config generator and deployer
- Side
- leader-election
- Config
- kubernetes
- deployment
- connectorRelease
- 9. Platform sections
- Solace PubSub+ Connector for IBM MQ — Configuration Guide
- docker
- Preflight
- podman
- The spec generator (`solmq-conn-util-generator.html`)
- solmq-conn-util -- development guide
- vt_windows.go
- 17. Framework Overrides and Other Settings Outside the Metadata
- YAML & Spring Boot Essentials (For Non-Spring Users)
- TestGeneratorPageKnownKeysInSync
- TestDeployPodmanRefusesWhatTheHostCannotHonourBeforeAnyWrite
- Verification Checklist
- 12. Spring Actuator / Management Endpoint
- 10. Solace Connector — Management & Leader Election
- 2. IBM MQ Connection
- Solace Message Headers Reference
- EngineInspectJSON
- 16. Spring Profiles & Config Locations
- 1. Solace Event Broker Connection
- 6. JMS Binding-Level Options (Consumer & Producer)
- 7. Solace Binding-Level Options (Consumer & Producer)

## God Nodes (most connected - your core abstractions)
1. `dispatch()` - 157 edges
2. `hasErr()` - 109 edges
3. `captureStderr()` - 85 edges
4. `write()` - 76 edges
5. `Build()` - 73 edges
6. `wfOK()` - 66 edges
7. `Download()` - 58 edges
8. `imageOK()` - 54 edges
9. `Defaults` - 49 edges
10. `vMQ()` - 47 edges

## Surprising Connections (you probably didn't know these)
- `3. Deploy execution` --references--> `CheckDeployCommand()`  [INFERRED]
  docs/DESIGN.md → internal/validate/validate.go
- `Solace API Properties (`api-properties`)` --references--> `JKS()`  [INFERRED]
  hafio-doc.md → internal/certfixture/certfixture.go
- `11. Spring SSL Bundles` --references--> `JKS()`  [INFERRED]
  hafio-doc.md → internal/certfixture/certfixture.go
- `14. JVM System Properties` --references--> `JKS()`  [INFERRED]
  hafio-doc.md → internal/certfixture/certfixture.go
- `The spec generator (`solmq-conn-util-generator.html`)` --references--> `Build()`  [INFERRED]
  docs/DEVELOPMENT.md → internal/consolidate/consolidate.go

## Import Cycles
- None detected.

## Communities (157 total, 18 thin omitted)

### Community 0 - "main.go"
Cohesion: 0.10
Nodes (17): absPath(), absResolver(), confirmRemove(), envPairs(), fileReader(), main(), platformSpellings(), promptPlatformMenu() (+9 more)

### Community 1 - ".collectKubernetes"
Cohesion: 0.20
Nodes (11): sortInstances(), confirmInstall(), instanceNames(), markMissing(), quoteAll(), MergeService(), ParseDeployment(), TestParseDeploymentAndService() (+3 more)

### Community 2 - "validate_extra_test.go"
Cohesion: 0.11
Nodes (67): TestCheckContainerCommandUnlistedBinaryRejected(), TestCheckKubeCommandDefaultKubectlUnvalidated(), TestCheckKubeCommandNowValidated(), TestContextAllowCommandsHonored(), baseKubeDeploy(), baseKubeService(), dockerOK(), kubeWith() (+59 more)

### Community 3 - "dockergen_test.go"
Cohesion: 0.08
Nodes (40): CreatedStore, Input, Instance, yw, composeEscape(), composeQuote(), flowList(), Render() (+32 more)

### Community 4 - "Validate"
Cohesion: 0.14
Nodes (19): File, shippedExamplesRequest(), TestEnvCreatedStoreExamplesValidWhenUncommented(), TestEnvExtraHostsAndResourcesExamplesValidWhenUncommented(), TestEnvExtraKeysExampleValidWhenUncommented(), testResolver(), TestShippedExamplesGenerateConfig(), TestWorkflow0TransformExampleValidWhenUncommented() (+11 more)

### Community 5 - "runner.go"
Cohesion: 0.14
Nodes (38): checkImageCommand(), podmanLiveChecks(), podmanResourceProblems(), TestPodmanResourceProblems(), firstLine(), probeOperatorSecrets(), 12. Runner seams, Docker() (+30 more)

### Community 6 - "checkExtraKeys"
Cohesion: 0.29
Nodes (11): CanonicalKey(), TestCanonicalKey(), canonicalMatch(), checkExtraKeys(), editDistance(), hasCipherKey(), isFalse(), isLiteral() (+3 more)

### Community 7 - "solmq-conn-util test catalogue"
Cohesion: 0.08
Nodes (25): cli, cmd/solmq-conn-util, Contents, internal/consolidate, internal/deploy, internal/dockergen, internal/examples, internal/gen (+17 more)

### Community 8 - "Bash Dev Script Tasks"
Cohesion: 0.17
Nodes (22): c(), expand(), finish(), host_arch(), host_os(), log_begin(), NO_COLOR, run() (+14 more)

### Community 9 - "PowerShell Dev Script Tasks"
Cohesion: 0.20
Nodes (13): Get-Log(), Get-Now(), Invoke-Logged(), Task-build(), Task-cov(), Task-graphify(), Task-regen(), Task-scan() (+5 more)

### Community 10 - "wf"
Cohesion: 0.13
Nodes (46): postureConn(), postureIssues(), postureSolace(), TestValidatePostureBinderConflict(), TestValidatePostureConnectionWarnsOnceWithReach(), TestValidatePostureDuplicateSpellings(), TestValidatePostureInlineSide(), TestValidatePostureSession() (+38 more)

### Community 11 - "TestGoldenKubernetesNoSecrets"
Cohesion: 0.19
Nodes (22): configMapDoc(), deploymentDoc(), dirReader(), envWithKube(), envWithKubeNoSyslog(), itoa(), lineDiff(), loadSpecs() (+14 more)

### Community 12 - "completion.go"
Cohesion: 0.20
Nodes (27): aliasPattern(), bashQuote(), completionFlags(), completionVerbs(), fishFlagSpec(), fishQuote(), fishSeenNames(), flagAliases() (+19 more)

### Community 13 - "testing.T"
Cohesion: 0.04
Nodes (101): TestWorkflowExamplesMatchGoldenSpecs(), TestGeneratorPageSelfTestNormalizesEmptyFindings(), TestContainerPathAndFileNameAgree(), TestStoreConfigured(), ParseEnv(), TestParseEnvEmpty(), TestParseEnvExtraHostsAndResources(), TestParseEnvExtraHostsAndResourcesUnsetAreZero() (+93 more)

### Community 14 - "deref"
Cohesion: 0.21
Nodes (16): checkCreateBlock(), checkExistingBlock(), checkKeyEntry(), checkStoreBlock(), envTransforms(), isNull(), deref(), extraKeys() (+8 more)

### Community 15 - "completion_test.go"
Cohesion: 0.15
Nodes (23): completionShells(), assertShellSafeName(), assertStrings(), between(), downloadJarTarget(), firstLineContaining(), hasWord(), linesContaining() (+15 more)

### Community 16 - "Cred"
Cohesion: 0.10
Nodes (10): storePasswordValue(), Security, Image, Cred, TestSideUsernameSecretBothSystems(), TestStoreSecretNilSafe(), TestUserSecretLiteralAndEnv(), placeholderSecretRef() (+2 more)

### Community 17 - "removeNamespace"
Cohesion: 0.16
Nodes (18): nsItemJSON(), nsList(), TestNamespaceOccupantsAreSortedAndLabelled(), TestNamespaceOccupantsRejectsUnreadableOutput(), TestNamespaceOccupantsRules(), TestOwnedNamesCoversEverythingThisReleaseCreates(), TestRemoveNamespaceNonTTYFailsFastNamingTheFlag(), TestRemoveNamespaceOccupiedLeavesItAlone() (+10 more)

### Community 18 - "crypto/x509.Certificate"
Cohesion: 0.10
Nodes (34): joinAliases(), readJKS(), SniffJKS(), build(), certAlias(), day(), dedupe(), encryptedKey() (+26 more)

### Community 19 - "runAction"
Cohesion: 0.18
Nodes (32): resolveTarget(), verbUsage(), runLifecycle(), runLogs(), allowCommandFlag(), collectFlagsAndDirs(), contains(), downloadDeployedImage() (+24 more)

### Community 21 - "Cmd"
Cohesion: 0.12
Nodes (11): clearScreen(), enableVirtualTerminal(), applyCmdEnv(), applyCmdInput(), resolveArgv0(), call, Cmd, fakeRunner (+3 more)

### Community 23 - "runner_test.go"
Cohesion: 0.13
Nodes (49): isClusterDefault(), isOurs(), cpusetMax(), currentUserName(), subIDCount(), subIDsFromFiles(), subIDWarnings(), fakeHostFiles() (+41 more)

### Community 24 - "RenderQuadlet"
Cohesion: 0.13
Nodes (22): leaderLabels(), RenderQuadlet(), seconds(), secretMount(), systemdEnv(), fullInput(), minimalInput(), syslogInput() (+14 more)

### Community 25 - "attachRunner"
Cohesion: 0.22
Nodes (8): attached, attachRunner, fakeCall, fakeRunner, queuedResp, queueRunner, streamed, streamRunner

### Community 26 - "issueWith"
Cohesion: 0.13
Nodes (29): extraMQ(), extraSolace(), runExtra(), siteIssues(), TestConnRefSideRejectsExtraKeys(), TestExtraKeysCheckedOnConnectionsSessionAndDefaults(), TestExtraKeysCipherSuiteClashesWithCipher(), TestExtraKeysCredentialSpellingIsAnError() (+21 more)

### Community 27 - ".stop"
Cohesion: 0.19
Nodes (15): newPipeReader(), progressErase(), TestNewProgressPicksOneRendering(), TestProgressOffAndNilWriteNothing(), TestProgressPauseHandsBackTheStream(), TestProgressSpinnerGoroutineAdvancesAndCountsSeconds(), TestProgressSpinnerNeverExceedsOneRow(), TestProgressSpinnerRewritesOneLineAndErases() (+7 more)

### Community 28 - "Defaults"
Cohesion: 0.16
Nodes (27): synthWorkflows(), Defaults, SameAPIPropertyKey(), TestSameAPIPropertyKey(), Workflow, checkSessionPosture(), checkValidateConflicts(), checkValidatePosture() (+19 more)

### Community 29 - "run"
Cohesion: 0.15
Nodes (17): run(), manyWorkflowsDir(), TestAllowCommandFlagRejectedOnGenerateAndValidate(), TestExamplesDefaultDir(), TestExamplesWriteSkipForceThenGenerate(), TestGenerateConfigEmitWriteError(), TestGenerateConfigStdoutAndFileMatch(), TestGenerateConfigTargetAliasResolves() (+9 more)

### Community 30 - "4. Workflow files"
Cohesion: 0.22
Nodes (9): 4.1 Top-level keys, 4.2 `solace:` side, 4.3 `mq:` side, 4.4 Reusing a connection (`conn-ref`), 4.5 Binders and durable names, 4.6 Passthrough keys, 4.7 Destination rules, 4.8 Transforms (+1 more)

### Community 31 - "statusreport.go"
Cohesion: 0.07
Nodes (39): heapValue(), parseHeap(), withUsed(), Banner(), banner(), Bytes(), canonicalRef(), Cores() (+31 more)

### Community 32 - "deploy_test.go"
Cohesion: 0.07
Nodes (67): yw, needsQuote(), QuoteScalar(), envValueQuote(), leaderMode(), ManagementPort(), nameOnlySecret(), NamespaceManifest() (+59 more)

### Community 43 - "Runner"
Cohesion: 0.29
Nodes (20): actDocker(), actKubernetes(), actPodman(), emit(), errExit(), failAll(), failFast(), genConfig() (+12 more)

### Community 44 - "storebuild_test.go"
Cohesion: 0.23
Nodes (30): KeyPKCS8(), NotCA(), PEM(), Build(), aliases(), chain(), derOf(), hasWarning() (+22 more)

### Community 45 - "testcatalog_test.go"
Cohesion: 0.32
Nodes (11): countDocShape(), countTestFuncs(), isPackageHeading(), isTableSeparatorRow(), parseTestCatalogSnapshot(), TestCountDocShapeCountsCaseRowsAndPackageSections(), TestCountTestFuncsWalksTreeSkippingDataDirs(), TestIsTableSeparatorRow() (+3 more)

### Community 46 - "libs_test.go"
Cohesion: 0.11
Nodes (47): Download(), sha1Hex(), syslogFixtures(), syslogFixturesWithDependency(), TestDownloadBadOmitLibFilePathIsSystemic(), TestDownloadByteCapTripLeavesNoTempFile(), TestDownloadCommentsOnlyOmitListFileOmitsNothing(), TestDownloadContentLengthMismatchLeavesNoTempFile() (+39 more)

### Community 47 - "with"
Cohesion: 0.07
Nodes (28): with, cache-from, cache-to, context, exit-code, fetch-depth, file, if-no-files-found (+20 more)

### Community 48 - "Kubernetes"
Cohesion: 0.13
Nodes (17): Input, KV, PullSecret, StoreFile, KubeOpts, SecretProbe, secretProbes(), TestKubernetesDeployApplyOnStdin() (+9 more)

### Community 49 - "Command Reference Details"
Cohesion: 0.10
Nodes (21): cli, Command details, deploy, download, examples, generate, help, logs (+13 more)

### Community 50 - "Golden Bash Completion"
Cohesion: 0.39
Nodes (8): solmq-conn-util.bash script, _solmq_conn_util(), _solmq_conn_util_flag_arg(), _solmq_conn_util_flags(), _solmq_conn_util_paths(), _solmq_conn_util_posarg(), _solmq_conn_util_sets(), _solmq_conn_util_targets()

### Community 51 - "Model"
Cohesion: 0.12
Nodes (19): acc, Binder, JMSBinding, MQBinder, SolaceBinder, SolaceBinding, appendPassthrough(), binderOwner() (+11 more)

### Community 52 - "validate.go"
Cohesion: 0.07
Nodes (61): checkStoreDefinition(), badAffinityNode(), checkContainerResources(), checkContainerStores(), checkContainerTarget(), checkCred(), checkDefaultsCredentials(), CheckDeployCommand() (+53 more)

### Community 54 - "Application"
Cohesion: 0.09
Nodes (37): Application(), blockKeys(), buildRich(), lineDiff(), renderLeaderFixture(), TestApplicationBlockScalarPassthrough(), TestApplicationConfigImport(), TestApplicationEmitsExactlyTheToolManagedKeys() (+29 more)

### Community 55 - "instanceSession"
Cohesion: 0.15
Nodes (27): anyIndex(), configuredInstanceName(), engineNames(), instanceCandidates(), instanceNoun(), isIndex(), kubeDiscovery(), namedInstance() (+19 more)

### Community 56 - "certfixture.go"
Cohesion: 0.13
Nodes (24): Key, Option, params, Trusted, AsCA(), DER(), Cert, Issue() (+16 more)

### Community 57 - "renderCommandsDoc"
Cohesion: 0.13
Nodes (20): abbrevFlagByShort(), abbrevTable(), addTargetAbbreviations(), countCells(), modeledAbbreviations(), renderedAbbreviations(), TestAbbreviationDocCoversModel(), TestAbbreviationDocTableShape() (+12 more)

### Community 58 - "verbUsage"
Cohesion: 0.20
Nodes (16): assertHelpWidth(), assertNoAliases(), TestCommandsModelMatchesUsage(), TestVerbUsagePages(), flagEntries(), pad(), targetEntries(), usageText() (+8 more)

### Community 59 - "maven_test.go"
Cohesion: 0.22
Nodes (37): TestDownloadMQOmitsAgainstTheDeployedLine(), TestDownloadSyslogEncoderFollowsConnectorLine(), TestDownloadSyslogWithNoReleaseOnTheLineIsSystemic(), metadataURL(), pomURL(), resolveClosure(), assertClosure(), dep() (+29 more)

### Community 60 - "write"
Cohesion: 0.13
Nodes (40): TestLifecycleVerbsActInPlace(), podmanEnv(), podmanQuadletHome(), TestAllowCommandFlagRepeatableThreadsToRunner(), TestDeployDockerPreflightFailureStopsBeforeWrite(), TestDeployDockerRefusesAMissingStoreFile(), TestDeployDockerSeamChildEnvCarriesCredentials(), TestDeployDockerSeamFailedRunLeavesNoComposeFile() (+32 more)

### Community 61 - "decodeCreate"
Cohesion: 0.18
Nodes (9): decodeCreate(), TestCredCreateRemovedKeys(), checkTolerations(), CredCreate, CredentialsSecret, Deployment, StoreCreate, StoresSecret (+1 more)

### Community 63 - "parse_test.go"
Cohesion: 0.09
Nodes (31): ApplyStats(), ApplyTop(), ObjectExists(), ParseApplication(), ParseInspect(), ParsePods(), SecretDataKeys(), splitKV() (+23 more)

### Community 64 - "libs/image_test.go"
Cohesion: 0.29
Nodes (12): loadImageLibs(), splitJarBasename(), TestEmbeddedListsMatchTheirConnectorLine(), TestEmbeddedOmitListFullyParses(), TestLoadImageLibsBadPathIsError(), TestLoadImageLibsEmbeddedDefault(), TestLoadImageLibsSkipsCommentsAndBlankLines(), TestLoadImageLibsSkipsUnsplittableLineWithoutFailing() (+4 more)

### Community 65 - "Resolver"
Cohesion: 0.15
Nodes (28): DockerStore, PodmanFile, StoreBuild, StoreUse, TestResolvePodmanFiles(), TestResolveStores(), kubeStoresSizeError(), podmanSecretSizeError() (+20 more)

### Community 66 - "CA"
Cohesion: 0.19
Nodes (20): CA(), Validity(), TestCheckExistingStoreFromOpenSSL(), TestResolvePodmanFilesOpensExistingStores(), b64(), TestSelectedStoreIsTheRequestOnKubernetes(), createdCA(), createdEnv() (+12 more)

### Community 67 - "ScriptInstalled"
Cohesion: 0.11
Nodes (18): ExecArgv(), InstallScript(), RunStatusScript(), ScriptInstalled(), TestExecArgvPerPlatform(), TestExecArgvRefusesATTYWithoutStdin(), TestExecArgvUnknownPlatform(), TestInstallScriptArgv() (+10 more)

### Community 68 - "gen.Resolver"
Cohesion: 0.11
Nodes (18): SecretRef, dockerConfigJSON(), TestResolveCredentials(), TestResolveStatusPasswordEmptyEnvFallsBackToRand(), TestResolveStatusPasswordEnvOverride(), TestResolveStatusPasswordFixedRand(), TestResolveStatusPasswordRandError(), podmanSecretRefs() (+10 more)

### Community 69 - "time.Time"
Cohesion: 0.12
Nodes (21): connectorIndex(), digestFrom(), engineComponents(), exitCode(), healthStatus(), instanceFromInspect(), instanceFromPod(), kubeItems() (+13 more)

### Community 70 - "statusreport/render.go"
Cohesion: 0.20
Nodes (18): DockerStorePlaceholders(), TestDockerStorePlaceholders(), View, groupOf(), JSON(), namespaceScope(), noteLine(), Render() (+10 more)

### Community 71 - "statusreport/render_test.go"
Cohesion: 0.22
Nodes (16): assertNoticeAtTop(), TestSupportNoticeInGeneratedDocs(), render(), sample(), TestJSONEmptyRunIsAnEmptyList(), TestJSONIsTheSameModelTheTablesRender(), TestRenderApplicationViewBasicAndDetails(), TestRenderContainerViewAllNamespacesLeadsWithNamespace() (+8 more)

### Community 72 - "mq"
Cohesion: 0.11
Nodes (17): channel, cipher, conn-name, key-alias, keystore, password-env, queue, queue-manager (+9 more)

### Community 73 - "solmq-conn-util configuration reference"
Cohesion: 0.10
Nodes (21): 10.1 Declaring a credential, 10.2 Mount names, 10.3 How each platform delivers them, 10.4 Registry credentials, 10. Secrets, 1. env.yaml layout, 2. Workflow discovery, 3. Variable expansion (+13 more)

### Community 74 - "scan_test.go"
Cohesion: 0.18
Nodes (23): isYAML(), matchStar(), sameFile(), Scan(), bases(), TestIsYAML(), TestMatchStar(), TestScanEmptyPatternDefaultsToStar() (+15 more)

### Community 75 - "podmanDeploy"
Cohesion: 0.12
Nodes (26): podmanDeploy(), podmanRemove(), previousStoreSecrets(), PodmanPlan, TestPodmanFileSecretNames(), TestPodmanUnitStoreSecrets(), PodmanFileSecretNames(), PodmanSecretStoreName() (+18 more)

### Community 76 - "Writer"
Cohesion: 0.33
Nodes (3): TestWriterLineIndent(), TestWriterRawPassthrough(), Writer

### Community 77 - "support_test.go"
Cohesion: 0.39
Nodes (8): TestAbbreviationDocInSync(), normLF(), TestCommandsDocInSync(), TestCompletionGoldenInSync(), supportNoticePlain(), TestSupportNoticeInGeneratorPage(), TestSupportNoticeInHandWrittenDocs(), Testing

### Community 78 - "libs/image.go"
Cohesion: 0.25
Nodes (8): imageSatisfies(), TestImageSatisfies(), TestValidateImageVersionQualifiers(), trimJarClassifier(), validateImageVersion(), versionComponent(), imageLibs, loadedImageLibs

### Community 79 - "Build"
Cohesion: 0.08
Nodes (33): Model, Opts, applyStatusAccess(), Build(), containsSub(), TestApplyStatusAccessAppendsAfterExistingUsers(), TestApplyStatusAccessExposureIsFixed(), TestApplyStatusAccessNoOperatorUsers() (+25 more)

### Community 80 - "runner_test.go"
Cohesion: 0.05
Nodes (59): How the suite is built, PodmanSecretCreate(), attachFiles(), contains(), helperProcessArgv(), readFile(), regularFile(), TestDockerImageCommand() (+51 more)

### Community 81 - "createdStoreDockerSpec"
Cohesion: 0.38
Nodes (7): createdStoreDockerSpec(), envValue(), imageStartReply(), TestDeployDockerCarriesCreatedStores(), TestDeployDockerPullsAnImageItCannotInspect(), TestDeployDockerRefusesAnImageStartingOtherwise(), TestRemoveDockerNeedsNoCreatedStoreSources()

### Community 82 - ".step"
Cohesion: 0.13
Nodes (9): newProgress(), progressElapsed(), progressTrim(), actStatus(), watchStatus(), progress, progressMode, statusOpts (+1 more)

### Community 83 - "maven.go"
Cohesion: 0.11
Nodes (32): acceptDependency(), compareVersions(), compareVersionSegment(), coordKey(), extractProperties(), fetchPOM(), groupPath(), highestStable() (+24 more)

### Community 85 - "jks.go"
Cohesion: 0.20
Nodes (4): jksCert(), sniff(), TestSniff(), format

### Community 86 - "solmq-conn-util operations reference"
Cohesion: 0.15
Nodes (13): 10. download jar, 11. What gets generated, 12. Shell completion, 1. Commands, 2. validate, 3. generate, 4. deploy, 5. remove (+5 more)

### Community 87 - "libs.go"
Cohesion: 0.11
Nodes (25): defaultClient(), downloadOne(), downloadWithVerification(), fetchSHA1Sidecar(), Input, Report, isRedirectStatus(), parseSHA1Sidecar() (+17 more)

### Community 88 - "TestSelectsStores"
Cohesion: 0.40
Nodes (6): kubeNoSecrets(), TestCredentialsFoundOutsideAWorkflowSide(), TestCredentialsNotWiredIsAnError(), TestCredentialsWiredNoError(), TestNoCredentialsNoError(), vSolacePlainTCP()

### Community 89 - ".name"
Cohesion: 0.31
Nodes (7): builtinList(), listRanges(), omitListProvenance(), TestBuiltinList(), TestBuiltinListPicksTheNearestLine(), TestEmbeddedListRange(), embeddedList

### Community 90 - "solaceSide"
Cohesion: 0.26
Nodes (16): propsNode(), TestApplyStatusAccessCarriesOperatorRoles(), TestBuildCarriesEachWorkflowsTransformBlocks(), TestBuildSolaceBinderPassesValidateCertificateThrough(), binderOfKind(), extraWF(), TestBuildCarriesExtraKeysOntoBothBinders(), TestBuildDropsExtraKeysTheToolManages() (+8 more)

### Community 91 - "runAsOf"
Cohesion: 0.33
Nodes (6): TestRunAsOfRefusesWhatValidateRefuses(), runAsOf(), ParseRunAs(), parseRunAsID(), TestDefaultRunAsIsNonRootAndParses(), TestParseRunAs()

### Community 92 - "SolaceProps"
Cohesion: 0.12
Nodes (20): Store, StoreSecret, StoreSources, TestStoreSecretParses(), SolaceProps(), defaults(), existing(), keys() (+12 more)

### Community 93 - "env.yaml"
Cohesion: 0.11
Nodes (17): image, name, tag, com.solace.connector, root, logging, level, management (+9 more)

### Community 94 - "Expand"
Cohesion: 0.16
Nodes (20): Expand(), expandMap(), expandString(), expandValue(), lookupOf(), TestExpandBareDollarVarUntouched(), TestExpandBracedVar(), TestExpandCredentialFieldLeftAlone() (+12 more)

### Community 95 - "FormatScalar"
Cohesion: 0.28
Nodes (8): TestFormatScalarQuoting(), TestMergeProp(), TestNodeToProps(), TestMergePropNestedValues(), FormatScalar(), mergeProp(), nodeToProps(), sameNode()

### Community 96 - "solmq-conn-util design notes"
Cohesion: 0.15
Nodes (13): 10. Status, logs and cli, 11. download jar, 13. Open questions against the 3.2.4 reference, 1. Architecture, 2. CLI, 3. Deploy execution, 4. Kubernetes, 5. Docker (+5 more)

### Community 98 - "main_test.go"
Cohesion: 0.04
Nodes (132): TestLifecycleVerbsRefuseBeforeActing(), dispatch(), captureStderr(), captureStdout(), containsToken(), downloadEnvWithImage(), podmanEnvSudo(), TestAbsPath() (+124 more)

### Community 100 - "TestDownloadSetMapMatchesModel"
Cohesion: 0.60
Nodes (6): assertSameNameSet(), keySet(), nameSet(), TestDispatchHandlersMatchModel(), TestDownloadSetMapMatchesModel(), TestPlatformMapsCoverThreeNames()

### Community 101 - "mq"
Cohesion: 0.11
Nodes (17): channel, cipher, conn-name, key-alias, keystore, password-env, queue, queue-manager (+9 more)

### Community 102 - "env"
Cohesion: 0.18
Nodes (17): steps, BUILD_TARGETS, GH_TOKEN, REF, SHIP_IMAGE, TAG, TARGET_ARCH, TARGET_OS (+9 more)

### Community 103 - "binaries"
Cohesion: 0.13
Nodes (15): if, needs, permissions, runs-on, strategy, permissions, binaries, target (+7 more)

### Community 104 - "stores"
Cohesion: 0.16
Nodes (15): pkcs12, existing, password-env, existing, password-env, existing, password-env, existing (+7 more)

### Community 105 - "RunAsID"
Cohesion: 0.12
Nodes (26): hostChecks(), dockerHostChecks(), missingStoreFiles(), mountChecks(), podmanHostChecks(), podmanReader(), rootlessIDs(), sharedIDs() (+18 more)

### Community 106 - ".add"
Cohesion: 0.28
Nodes (13): YAMLKind(), checkContentType(), checkMisplacedTransform(), checkPayloadBlock(), checkTransform(), checkTransformEnabled(), checkTransformExpressions(), checkTransformHeaders() (+5 more)

### Community 107 - "Getting started with solmq-conn-util"
Cohesion: 0.25
Nodes (8): 1. Install, 2. Write a spec, 3. Validate and preview, 4. Add a platform section, 5. Deploy, 6. Check, read logs, tear down, Getting started with solmq-conn-util, Where next

### Community 108 - "yw"
Cohesion: 0.15
Nodes (24): Binding, Session, WorkflowEnable, built, Bundle, LeaderElectionModel, Management, Model (+16 more)

### Community 109 - "solmq-conn-util troubleshooting"
Cohesion: 0.22
Nodes (9): Contents, Passthrough keys, Platforms, Secrets and credentials, solmq-conn-util troubleshooting, Status, logs and cli, TLS, Upgrading from an earlier release (+1 more)

### Community 110 - "jobs"
Cohesion: 0.15
Nodes (13): needs, uses, jobs, gates, plan, release, ship_binaries, ship_image (+5 more)

### Community 112 - "mq"
Cohesion: 0.17
Nodes (12): connections, mq-archive, prod-solace, mq, channel, cipher, conn-name, password-env (+4 more)

### Community 113 - "javaCtx"
Cohesion: 0.67
Nodes (3): javaCtx(), TestJavaOptionsAcceptsJVMSyntax(), TestJavaOptionsRejectsWhatThePlatformsReadDifferently()

### Community 114 - "resolveInstanceSession"
Cohesion: 0.23
Nodes (11): instanceCommand(), instanceNamespace(), loadInstanceEnv(), resolveInstanceSession(), actShell(), attachShell(), checkShellFlags(), ignoreInterruptWhileAttached() (+3 more)

### Community 115 - "GeneratePodman"
Cohesion: 0.08
Nodes (42): Mount, 7. Container posture, mount, synthTLSWorkflowFiles(), TestGenerateDockerBasics(), TestGenerateDockerCarriesStatusScript(), TestGenerateExtraHostsAndResourcesReachEachPlatform(), TestGenerateJavaOptionsReachEveryPlatform() (+34 more)

### Community 116 - "buildLeaderElection"
Cohesion: 0.23
Nodes (12): leaderNameFn, secretFn, buildBundle(), buildLeaderElection(), TestBuildLeaderElection(), TestBuildLeaderElectionSessionPassthroughCollision(), TestBuildSeparateStoresPerConnection(), testSecretRef() (+4 more)

### Community 117 - "defsWithStores"
Cohesion: 0.11
Nodes (28): registryImage(), retiredNamesKube(), TestDerivedNamesMustFitALabel(), TestRetiredCreateNamesNeedAKey(), TestRetiredCreateNamesReportedOnlyByValidate(), TestClusterOnlyStoreNeedsAHostSource(), TestConnectionDefinitionValidation(), TestNoStoresWiringWarning() (+20 more)

### Community 118 - "7. status"
Cohesion: 0.29
Nodes (7): 7.1 Container view, 7.2 Application view, 7.3 Installing the status script, 7.4 Flags, 7.5 Exit code and cost, 7.6 Instances this tool did not deploy, 7. status

### Community 119 - "image"
Cohesion: 0.18
Nodes (11): env, DOCKERFILE, NO_COLOR, PLATFORMS, env, if, needs, outputs (+3 more)

### Community 120 - "Env"
Cohesion: 0.09
Nodes (29): Instance, TestDockerRejectsUnsafeCommand(), TestDockerUnknownAction(), TestDockerUpAndDown(), workflowsFromRaw(), JavaOptions, applyDockerDefaults(), applyPodmanDefaults() (+21 more)

### Community 121 - "solmq-conn-util abbreviations"
Cohesion: 0.33
Nodes (6): Flag abbreviations, Notes, Platform abbreviations, solmq-conn-util abbreviations, Target abbreviations, Verb abbreviations

### Community 122 - "solmq-conn-util command reference"
Cohesion: 0.33
Nodes (6): All commands, Command tree, Exit codes, Flags, Platform resolution, solmq-conn-util command reference

### Community 123 - "filenameFromEscapedPath"
Cohesion: 0.33
Nodes (6): filenameFromEscapedPath(), TestFilenameFromEscapedPathAcceptsPlainName(), TestFilenameFromEscapedPathRejectsEscapedTraversal(), TestValidateFilenameShapeAccepts(), TestValidateFilenameShapeRejections(), validateFilenameShape()

### Community 124 - "LogsArgv"
Cohesion: 0.40
Nodes (6): LogsArgv(), logsCommonFlags(), TestLogsArgvPerPlatform(), TestLogsArgvRefusesPreviousOffKubernetes(), TestLogsArgvUnknownPlatform(), LogsOpts

### Community 125 - "auto-complete"
Cohesion: 0.40
Nodes (5): auto-complete, `solmq-conn-util auto-complete bash`, `solmq-conn-util auto-complete fish`, `solmq-conn-util auto-complete powershell`, `solmq-conn-util auto-complete zsh`

### Community 126 - "tag.yml"
Cohesion: 0.22
Nodes (8): concurrency, cancel-in-progress, group, name, on, push, permissions, tags

### Community 127 - "solace"
Cohesion: 0.22
Nodes (9): REAPPLY_SUBSCRIPTIONS, solace, api-properties, client-username, host, key-alias, keystore, msg-vpn (+1 more)

### Community 128 - "solmq-conn-util -- Solace IBM MQ Connector config generator and deployer"
Cohesion: 0.50
Nodes (4): Commands, Documentation, Quick start, solmq-conn-util -- Solace IBM MQ Connector config generator and deployer

### Community 129 - "Side"
Cohesion: 0.13
Nodes (18): fixedLeaderNames(), leaderSession(), TLSConfig, TestLeaderElectionEffectiveMode(), TestTLSConfigStoreLookup(), Side, TestConnRefSideMayTuneBinding(), TestResolveConnRef() (+10 more)

### Community 130 - "leader-election"
Cohesion: 0.22
Nodes (9): back-off-initial-interval, back-off-max-interval, back-off-multiplier, max-attempts, leader-election, conn-ref, fail-over, mode (+1 more)

### Community 131 - "Config"
Cohesion: 0.24
Nodes (17): Config(), issuesContain(), synthWorkflowFiles(), TestConfigCarriesExtraKeysEndToEnd(), TestConfigCarriesSecurityUserRoles(), TestConfigNoSecretsLeak(), TestConfigNumbersWorkflowsInLsOrder(), TestConfigRejectsExtraKeysBesideConnRef() (+9 more)

### Community 132 - "kubernetes"
Cohesion: 0.25
Nodes (8): create, kubernetes, command, secrets, service, credentials, enabled, port

### Community 133 - "deployment"
Cohesion: 0.29
Nodes (7): name, namespace, replicas, resources, deployment, cpu, memory

### Community 134 - "connectorRelease"
Cohesion: 0.29
Nodes (7): connectorRelease(), imageNameTag(), releaseTag(), TestConnectorRelease(), TestEmbeddedListsTable(), TestImageNameTag(), syslogLine()

### Community 135 - "9. Platform sections"
Cohesion: 0.33
Nodes (6): 9.1 Keys common to every platform, 9.2 kubernetes, 9.3 docker, 9.4 podman, 9.5 Run-as and hardening, 9. Platform sections

### Community 136 - "Solace PubSub+ Connector for IBM MQ — Configuration Guide"
Cohesion: 0.12
Nodes (15): 11. Spring SSL Bundles, 13. Logging, 14. JVM System Properties, 15. Environment Variable Overrides, 3. Spring Cloud Stream — Binders, 4. Spring Cloud Stream — Bindings (Workflows), 5. JMS Binder Options, 8. Solace Connector — Workflow Configuration (+7 more)

### Community 137 - "docker"
Cohesion: 0.33
Nodes (6): docker, command, name, ports, project-name, restart

### Community 138 - "Preflight"
Cohesion: 0.12
Nodes (15): canIDenied(), canIProbe(), Preflight(), TestPreflightDockerArgvIsInfo(), TestPreflightExtraAllowedThreadsThrough(), TestPreflightFailureWrapsPlatformHint(), TestPreflightKubernetesArgvDeployNoNamespace(), TestPreflightKubernetesArgvRemoveWithNamespace() (+7 more)

### Community 139 - "podman"
Cohesion: 0.40
Nodes (5): podman, command, name, ports, restart

### Community 140 - "The spec generator (`solmq-conn-util-generator.html`)"
Cohesion: 0.21
Nodes (13): The spec generator (`solmq-conn-util-generator.html`), defaultsFromRaw(), applyDest(), nodePtr(), presentBlock(), rawDefaults, rawLeader, rawManagement (+5 more)

### Community 141 - "solmq-conn-util -- development guide"
Cohesion: 0.50
Nodes (4): Build, Release checklist, Release (CI), solmq-conn-util -- development guide

### Community 142 - "vt_windows.go"
Cohesion: 0.22
Nodes (3): fileOwner(), fileOwner(), enableVirtualTerminal()

### Community 143 - "17. Framework Overrides and Other Settings Outside the Metadata"
Cohesion: 0.25
Nodes (8): 17.1 Framework default overrides, 17.2 Connector id and log rate limiting, 17.3 JMS listener receive timeout, 17.4 Launcher settings (`loader.*`), 17.5 Profiles and logback variables, 17.6 `endpoint-access.custom-filters`, 17.7 Keys not enumerated here, 17. Framework Overrides and Other Settings Outside the Metadata

### Community 144 - "YAML & Spring Boot Essentials (For Non-Spring Users)"
Cohesion: 0.25
Nodes (8): Converting YAML Keys to Environment Variables, Property Placeholders (`${}`), Property Precedence (Highest → Lowest), Relaxed Binding (kebab-case vs camelCase), Single Binder vs Multi-Binder Syntax, The `undefined` Binder, YAML Indentation, YAML & Spring Boot Essentials (For Non-Spring Users)

### Community 145 - "TestGeneratorPageKnownKeysInSync"
Cohesion: 0.38
Nodes (7): dropManaged(), pageKeyList(), TestGeneratorPageKnownKeysInSync(), CredentialKeys(), KnownKeys(), TestToolManagedKeysAreSchemaKeys(), ToolManagedKeys()

### Community 146 - "TestDeployPodmanRefusesWhatTheHostCannotHonourBeforeAnyWrite"
Cohesion: 0.40
Nodes (6): hostInfoJSON(), podmanLiveEnv(), TestDeployPodmanRefusesWhatTheHostCannotHonourBeforeAnyWrite(), TestPodmanLiveChecks(), TestValidatePodmanHostProbesAreOptional(), TestValidateReportsPodmanHostProblems()

### Community 147 - "Verification Checklist"
Cohesion: 0.33
Nodes (6): 1. Mechanical diff against the bundled property catalog (recommended), 2. Live actuator introspection (verifies the JSON samples in [Section 12](#12-spring-actuator--management-endpoint)), 3. GitHub source spot-check, 4. Transform-expression smoke test (for [Section 8](#8-solace-connector--workflow-configuration)), Verification Checklist, What to update after verifying

### Community 148 - "12. Spring Actuator / Management Endpoint"
Cohesion: 0.40
Nodes (5): 12. Spring Actuator / Management Endpoint, Connector Metrics, Sample Responses, Solace Binder Health Statuses, Solace Binder Metrics

### Community 149 - "10. Solace Connector — Management & Leader Election"
Cohesion: 0.50
Nodes (4): 10. Solace Connector — Management & Leader Election, Active-Standby Configuration, Failover Configuration, Leader Election Mode

### Community 150 - "2. IBM MQ Connection"
Cohesion: 0.50
Nodes (4): 2. IBM MQ Connection, Additional Properties (`additional-properties`), Core Connection Properties, JNDI Configuration (Alternative to Manual)

### Community 151 - "Solace Message Headers Reference"
Cohesion: 0.50
Nodes (4): Header availability in transform expressions, Solace Binder Headers (`solace_scst_*`), Solace Message Headers Reference, Solace Message Headers (`solace_*`)

### Community 152 - "EngineInspectJSON"
Cohesion: 0.50
Nodes (4): EngineInspectJSON(), TestEngineInspectJSONArgv(), TestEngineInspectJSONFailureNamesTheTargets(), TestEngineInspectJSONNoNamesIsAnErrorAndRunsNothing()

### Community 153 - "16. Spring Profiles & Config Locations"
Cohesion: 0.67
Nodes (3): 16. Spring Profiles & Config Locations, Config File Locations, Spring Profiles

### Community 154 - "1. Solace Event Broker Connection"
Cohesion: 0.67
Nodes (3): 1. Solace Event Broker Connection, Core Connection Properties, Solace API Properties (`api-properties`)

### Community 155 - "6. JMS Binding-Level Options (Consumer & Producer)"
Cohesion: 0.67
Nodes (3): 6. JMS Binding-Level Options (Consumer & Producer), Consumer Options, Producer Options

### Community 156 - "7. Solace Binding-Level Options (Consumer & Producer)"
Cohesion: 0.67
Nodes (3): 7. Solace Binding-Level Options (Consumer & Producer), Consumer Options, Producer Options

## Knowledge Gaps
- **11 isolated node(s):** `github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn`, `NO_COLOR`, `internal/consolidate`, `internal/deploy`, `internal/gen` (+6 more)
  These have ≤1 connection - possible missing edges or undocumented components. (Counts symbols only; 426 node(s) total have ≤1 connection when file, concept and rationale nodes are included.)
- **18 thin communities (<3 nodes) omitted from report** — run `graphify query` to explore isolated nodes.

## Suggested Questions
_Questions this graph is uniquely positioned to answer:_

- **Why does `JKS()` connect `certfixture.go` to `Solace PubSub+ Connector for IBM MQ — Configuration Guide`, `1. Solace Event Broker Connection`, `storebuild_test.go`, `CA`?**
  _High betweenness centrality (0.056) - this node is a cross-community bridge._
- **Are the 152 inferred relationships involving `dispatch()` (e.g. with `TestLifecycleVerbsActInPlace()` and `TestLifecycleVerbsRefuseBeforeActing()`) actually correct?**
  _`dispatch()` has 152 INFERRED edges - model-reasoned connections that need verification._
- **What connects `github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn`, `NO_COLOR`, `internal/consolidate` to the rest of the system?**
  _11 weakly-connected nodes found - possible documentation gaps or missing edges._
- **Should `main.go` be split into smaller, more focused modules?**
  _Cohesion score 0.10333333333333333 - nodes in this community are weakly interconnected._
- **Why does `Solace PubSub+ Connector for IBM MQ — Configuration Guide` connect `Solace PubSub+ Connector for IBM MQ — Configuration Guide` to `17. Framework Overrides and Other Settings Outside the Metadata`, `YAML & Spring Boot Essentials (For Non-Spring Users)`, `Verification Checklist`, `12. Spring Actuator / Management Endpoint`, `10. Solace Connector — Management & Leader Election`, `2. IBM MQ Connection`, `Solace Message Headers Reference`, `16. Spring Profiles & Config Locations`, `1. Solace Event Broker Connection`, `6. JMS Binding-Level Options (Consumer & Producer)`, `7. Solace Binding-Level Options (Consumer & Producer)`?**
  _High betweenness centrality (0.044) - this node is a cross-community bridge._
- **Are the 82 inferred relationships involving `hasErr()` (e.g. with `TestCheckContainerCommandUnlistedBinaryRejected()` and `TestCheckKubeCommandDefaultKubectlUnvalidated()`) actually correct?**
  _`hasErr()` has 82 INFERRED edges - model-reasoned connections that need verification._
- **Should `validate_extra_test.go` be split into smaller, more focused modules?**
  _Cohesion score 0.11237928007023705 - nodes in this community are weakly interconnected._