# Graph Report - solace-ibmmq-connector-helper  (2026-12-13)

## Corpus Check
- 164 files · ~515,971 words
- Verdict: corpus is large enough that graph structure adds value.
- Unclassified: 9 file(s) not represented in the graph (top: (none) 4, .list 3, .graphify-bak 1)

## Summary
- 3291 nodes · 13237 edges · 160 communities (142 shown, 18 thin omitted)
- Extraction: 85% EXTRACTED · 15% INFERRED · 0% AMBIGUOUS · INFERRED: 1972 edges (avg confidence: 0.86)
- Token cost: 17,692 input · 1,241 output

## Graph Freshness
- Built from commit: `94132636`
- Run `git rev-parse HEAD` and compare to check if the graph is stale.
- Run `graphify update .` after code changes (no API cost).

## Community Hubs (Navigation)
- deployedPodman
- .step
- validate_extra_test.go
- dockergen_test.go
- statusreport/render_test.go
- deploy_test.go
- checkExtraKeys
- solmq-conn-util test catalogue
- Bash Dev Script Tasks
- PowerShell Dev Script Tasks
- wf
- scan_test.go
- completion.go
- TestGoldenKubernetesNoSecrets
- progressOn
- completion_test.go
- statusscript_test.go
- github.com/hafio/go-deploy-utility/runner.Runner
- crypto/x509.Certificate
- runAction
- Image
- Go Module Definition
- runner_test.go
- hostReader
- main_test.go
- issueWith
- .stop
- Defaults
- runKube
- deployDocker
- statusreport.go
- correctness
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
- hostFacts
- storebuild_test.go
- testcatalog_test.go
- libs_test.go
- deref
- env.yaml
- Command Reference Details
- Golden Bash Completion
- Store
- Context
- Application
- instanceSession
- certfixture.go
- renderCommandsDoc
- verbUsage
- maven_test.go
- write
- Findings by area
- sinceFlag
- mq
- TestValidateReadsWhatDeployReads
- Resolver
- mq
- runner_test.go
- rootless_test.go
- time.Time
- statusreport/render.go
- checkLibs
- os.File
- solmq-conn-util configuration reference
- main_test.go
- ParseWorkflow
- Writer
- support_test.go
- libs/image.go
- Model
- conventions
- testing.T
- resolveStatusPassword
- maven.go
- rawDefaults
- solmq-conn-util operations reference
- libs.go
- Solace PubSub+ Connector for IBM MQ — Configuration Guide
- Side
- solaceSide
- decodeCreate
- solmq-conn-util troubleshooting
- vt_windows.go
- Expand
- stores
- buildLeaderElection
- repeatableName
- SolaceProps
- tailFlag
- encoding/json.RawMessage
- Critical review - solmq-conn-util
- solmq-conn-util design notes
- Platform parity: solmq-conn-util and solace-util
- TestAliasDeclarationsFollowTheSharedRules
- ParseApplication
- .add
- Getting started with solmq-conn-util
- yw
- libs/image_test.go
- mq
- Decisions on the 2026-11-11 critical review
- Podman
- .stop
- builtinList
- GenerateDocker
- gen_extra_test.go
- checkKube
- CommandRules
- cicd
- renderShapes
- solmq-conn-util abbreviations
- Build
- 4. Workflow files
- GenerateKubernetes
- solace
- leader-election
- 17. Framework Overrides and Other Settings Outside the Metadata
- 6. TLS stores
- YAML & Spring Boot Essentials (For Non-Spring Users)
- kubernetes
- allowCommandValue
- quality
- expandValue
- TestSanitizeAndIsTCPS
- PodmanSecretStoreName
- solmq-conn-util -- development guide
- validate_extra_test.go
- deployment
- JavaOptions
- Port
- dockerHostChecks
- Verification Checklist
- docker
- SafeToken
- auto-complete
- 10. Secrets
- resilience
- tests
- 12. Spring Actuator / Management Endpoint
- podman
- LogsArgv
- 10. Solace Connector — Management & Leader Election
- 2. IBM MQ Connection
- Solace Message Headers Reference
- 16. Spring Profiles & Config Locations
- 1. Solace Event Broker Connection
- 6. JMS Binding-Level Options (Consumer & Producer)
- 7. Solace Binding-Level Options (Consumer & Producer)
- checkContainerResources

## God Nodes (most connected - your core abstractions)
1. `testApp()` - 193 edges
2. `dispatch()` - 164 edges
3. `hasErr()` - 110 edges
4. `captureStderr()` - 94 edges
5. `write()` - 77 edges
6. `bg()` - 77 edges
7. `Run()` - 76 edges
8. `Build()` - 74 edges
9. `wfOK()` - 66 edges
10. `Download()` - 58 edges

## Surprising Connections (you probably didn't know these)
- `9. Secrets` --references--> `statusPasswordFor()`  [INFERRED]
  docs/DESIGN.md → internal/gen/gen.go
- `6. Podman` --references--> `ResolveQuadletScope()`  [INFERRED]
  docs/DESIGN.md → internal/runner/runner.go
- `Solace API Properties (`api-properties`)` --references--> `JKS()`  [INFERRED]
  hafio-doc.md → internal/certfixture/certfixture.go
- `11. Spring SSL Bundles` --references--> `JKS()`  [INFERRED]
  hafio-doc.md → internal/certfixture/certfixture.go
- `14. JVM System Properties` --references--> `JKS()`  [INFERRED]
  hafio-doc.md → internal/certfixture/certfixture.go

## Import Cycles
- None detected.

## Communities (160 total, 18 thin omitted)

### Community 0 - "deployedPodman"
Cohesion: 0.29
Nodes (13): creates(), deployedPodman(), TestDeployPodmanChangedButStoppedAsksNothing(), TestDeployPodmanChangedSecretAsksThenWritesOnlyIt(), TestDeployPodmanChangedUnitAsksAndWritesOnlyIt(), TestDeployPodmanDeclinedWritesNothing(), TestDeployPodmanNonTTYFailsNamingTheFlagAndWritesNothing(), TestDeployPodmanNoPromptApproves() (+5 more)

### Community 1 - ".step"
Cohesion: 0.13
Nodes (13): noPodsFound(), sortInstances(), confirmInstall(), instanceNames(), markMissing(), quoteAll(), MergeService(), ParseDeployment() (+5 more)

### Community 2 - "validate_extra_test.go"
Cohesion: 0.08
Nodes (77): approved(), TestCheckContainerCommandUnlistedBinaryRejected(), TestCheckKubeCommandDefaultKubectlUnvalidated(), TestCheckKubeCommandNowValidated(), TestContextAllowCommandsHonored(), registryImage(), retiredNamesKube(), TestDerivedNamesMustFitALabel() (+69 more)

### Community 3 - "dockergen_test.go"
Cohesion: 0.08
Nodes (38): CreatedStore, Input, Instance, yw, Render(), renderContentConfig(), renderHealthcheck(), renderService() (+30 more)

### Community 4 - "statusreport/render_test.go"
Cohesion: 0.21
Nodes (17): connectionsReport(), render(), sample(), TestJSONEmptyRunIsAnEmptyList(), TestJSONIsTheSameModelTheTablesRender(), TestRenderApplicationViewBasicAndDetails(), TestRenderConnectionsAndDegradedWorkflows(), TestRenderContainerViewAllNamespacesLeadsWithNamespace() (+9 more)

### Community 5 - "deploy_test.go"
Cohesion: 0.07
Nodes (72): Input, Instance, KV, StoreFile, storeItem, storeSource, yw, needsQuote() (+64 more)

### Community 6 - "checkExtraKeys"
Cohesion: 0.17
Nodes (18): pageKeyList(), TestGeneratorPageKnownKeysInSync(), CanonicalKey(), CredentialKeys(), KnownKeys(), TestCanonicalKey(), TestToolManagedKeysAreSchemaKeys(), ToolManagedKeys() (+10 more)

### Community 7 - "solmq-conn-util test catalogue"
Cohesion: 0.07
Nodes (31): cli, cmd/solmq-conn-util, Contents, internal/consolidate, internal/deploy, internal/dockergen, internal/examples, internal/gen (+23 more)

### Community 8 - "Bash Dev Script Tasks"
Cohesion: 0.17
Nodes (22): c(), expand(), finish(), host_arch(), host_os(), log_begin(), NO_COLOR, run() (+14 more)

### Community 9 - "PowerShell Dev Script Tasks"
Cohesion: 0.20
Nodes (13): Get-Log(), Get-Now(), Invoke-Logged(), Task-build(), Task-cov(), Task-graphify(), Task-regen(), Task-scan() (+5 more)

### Community 10 - "wf"
Cohesion: 0.14
Nodes (50): postureConn(), postureIssues(), postureSolace(), TestValidatePostureBinderConflict(), TestValidatePostureConnectionWarnsOnceWithReach(), TestValidatePostureDuplicateSpellings(), TestValidatePostureInlineSide(), TestValidatePostureSession() (+42 more)

### Community 11 - "scan_test.go"
Cohesion: 0.18
Nodes (23): isYAML(), matchStar(), sameFile(), Scan(), bases(), TestIsYAML(), TestMatchStar(), TestScanEmptyPatternDefaultsToStar() (+15 more)

### Community 12 - "completion.go"
Cohesion: 0.20
Nodes (27): aliasPattern(), bashQuote(), completionFlags(), completionVerbs(), fishFlagSpec(), fishQuote(), fishSeenNames(), flagAliases() (+19 more)

### Community 13 - "TestGoldenKubernetesNoSecrets"
Cohesion: 0.20
Nodes (22): configMapDoc(), deploymentDoc(), dirReader(), envWithKube(), envWithKubeNoSyslog(), itoa(), lineDiff(), loadSpecs() (+14 more)

### Community 14 - "progressOn"
Cohesion: 0.25
Nodes (18): liveApp(), progressErase(), progressOn(), TestNewProgressPicksOneRendering(), TestProgressDoneLinesCarryTheirOwnTime(), TestProgressPauseHandsBackTheStream(), TestProgressSpinnerGoroutineAdvancesAndCountsSeconds(), TestProgressSpinnerNeverExceedsOneRow() (+10 more)

### Community 15 - "completion_test.go"
Cohesion: 0.15
Nodes (24): completionShells(), assertShellSafeName(), assertStrings(), between(), downloadJarTarget(), firstLineContaining(), hasWord(), linesContaining() (+16 more)

### Community 16 - "statusscript_test.go"
Cohesion: 0.12
Nodes (33): breEscape(), Render(), runBindingBinders(), runScriptFunction(), scriptFunction(), splitDetailsBlock(), splitHealthBlock(), TestBindingBindersPairsEachBindingWithItsBinder() (+25 more)

### Community 17 - "github.com/hafio/go-deploy-utility/runner.Runner"
Cohesion: 0.09
Nodes (52): waitForRollout(), checkImageCommand(), preflightRead(), defaultAnswer(), scriptOut(), ensureNamespace(), podmanLiveChecks(), podmanResourceProblems() (+44 more)

### Community 18 - "crypto/x509.Certificate"
Cohesion: 0.09
Nodes (38): jksCert(), joinAliases(), readJKS(), sniff(), SniffJKS(), build(), certAlias(), day() (+30 more)

### Community 19 - "runAction"
Cohesion: 0.08
Nodes (77): resolveTarget(), runLifecycle(), runLogs(), absPath(), absResolver(), actDocker(), actKubernetes(), actPodman() (+69 more)

### Community 21 - "Image"
Cohesion: 0.16
Nodes (13): PullSecret, dockerConfigJSON(), resolvePullSecret(), decodeAuths(), kubeEnvWithPull(), TestDockerConfigJSON(), TestDockerConfigJSONEscapesAwkwardValues(), TestGenerateKubernetesImagePull() (+5 more)

### Community 23 - "runner_test.go"
Cohesion: 0.09
Nodes (78): cpusetMax(), currentUserName(), TestCpusetMax(), TestCurrentUserNameIsTheEffectiveUser(), existingPKCS12, existingPKCS12Shell, shellContentInfo, DurableName() (+70 more)

### Community 24 - "hostReader"
Cohesion: 0.18
Nodes (15): podmanReader(), rootlessIDs(), sharedIDs(), skipOffUnix(), TestHostReaderFollowsTheKernelsRule(), TestMissingStoreFiles(), TestPodmanReader(), TestRootlessReaderSeesTheInvokersGroup() (+7 more)

### Community 25 - "main_test.go"
Cohesion: 0.06
Nodes (106): TestLifecycleRolloutWait(), TestLifecycleVerbsRefuseBeforeActing(), dispatch(), captureStderr(), captureStdout(), containsToken(), downloadEnvWithImage(), reconnectingReport() (+98 more)

### Community 26 - "issueWith"
Cohesion: 0.13
Nodes (29): extraMQ(), extraSolace(), runExtra(), siteIssues(), TestConnRefSideRejectsExtraKeys(), TestExtraKeysCheckedOnConnectionsSessionAndDefaults(), TestExtraKeysCipherSuiteClashesWithCipher(), TestExtraKeysCredentialSpellingIsAnError() (+21 more)

### Community 27 - ".stop"
Cohesion: 0.16
Nodes (6): progressElapsed(), progressTrim(), progress, progressMode, watchFlag, watchIO

### Community 28 - "Defaults"
Cohesion: 0.12
Nodes (32): leaderMode(), synthWorkflows(), Defaults, SameAPIPropertyKey(), TestSameAPIPropertyKey(), Workflow, checkSessionPosture(), checkValidateConflicts() (+24 more)

### Community 29 - "runKube"
Cohesion: 0.12
Nodes (38): gateKube(), kubeFixture(), nsItemJSON(), nsList(), removeResp(), runKube(), TestCliEngineArgvShape(), TestCliKubernetesArgvShape() (+30 more)

### Community 30 - "deployDocker"
Cohesion: 0.24
Nodes (18): createdStoreDockerSpec(), envValue(), imageStartReply(), TestDeployDockerCarriesCreatedStores(), TestDeployDockerPullsAnImageItCannotInspect(), TestRemoveDockerNeedsNoCreatedStoreSources(), deployDocker(), dockerDigestOf() (+10 more)

### Community 31 - "statusreport.go"
Cohesion: 0.07
Nodes (40): ApplyTop(), heapValue(), parseHeap(), TestApplyTop(), withUsed(), Banner(), banner(), Bytes() (+32 more)

### Community 32 - "correctness"
Cohesion: 0.11
Nodes (18): correctness, CR-0005 [blocker] [new] Passthrough map keys are written into application.yml unquoted and unchecked; a key holding a newline adds lines, CR-0006 [major] [new] Engine calls use the unexpanded env.yaml while validate and the rendered artifacts use the expanded one, CR-0007 [major] [new] remove can delete a namespace that still holds kinds its listing never asks for, also under --no-prompt, CR-0008 [major] [new] docker remove resolves every -env credential and refuses when one is not exported, CR-0009 [minor] [new] cipher and key-alias reach application.yml unquoted, CR-0010 [minor] [new] An aliased or non-mapping passthrough block is dropped without a message, CR-0011 [minor] [new] solace-defaults is passed through unchecked while mq-defaults rejects credentials and tool-managed keys (+10 more)

### Community 43 - "hostFacts"
Cohesion: 0.13
Nodes (25): hostChecks(), podmanRemove(), previousStoreSecrets(), ordinaryHost(), checkLinger(), checkSubIDs(), liveHost(), rootlessHostErrors() (+17 more)

### Community 44 - "storebuild_test.go"
Cohesion: 0.22
Nodes (33): CA(), KeyPKCS8(), NotCA(), PEM(), TestBuildStoreReadsEverySourceByPosition(), Build(), aliases(), chain() (+25 more)

### Community 45 - "testcatalog_test.go"
Cohesion: 0.32
Nodes (11): countDocShape(), countTestFuncs(), isPackageHeading(), isTableSeparatorRow(), parseTestCatalogSnapshot(), TestCountDocShapeCountsCaseRowsAndPackageSections(), TestCountTestFuncsWalksTreeSkippingDataDirs(), TestIsTableSeparatorRow() (+3 more)

### Community 46 - "libs_test.go"
Cohesion: 0.09
Nodes (57): Download(), filenameFromEscapedPath(), sha1Hex(), syslogFixtures(), syslogFixturesWithDependency(), TestDownloadBadOmitLibFilePathIsSystemic(), TestDownloadByteCapTripLeavesNoTempFile(), TestDownloadCommentsOnlyOmitListFileOmitsNothing() (+49 more)

### Community 47 - "deref"
Cohesion: 0.21
Nodes (16): checkCreateBlock(), checkExistingBlock(), checkKeyEntry(), checkStoreBlock(), envTransforms(), isNull(), deref(), extraKeys() (+8 more)

### Community 48 - "env.yaml"
Cohesion: 0.11
Nodes (17): image, name, tag, com.solace.connector, root, logging, level, management (+9 more)

### Community 49 - "Command Reference Details"
Cohesion: 0.10
Nodes (21): cli, Command details, deploy, download, examples, generate, help, logs (+13 more)

### Community 50 - "Golden Bash Completion"
Cohesion: 0.39
Nodes (8): solmq-conn-util.bash script, _solmq_conn_util(), _solmq_conn_util_flag_arg(), _solmq_conn_util_flags(), _solmq_conn_util_paths(), _solmq_conn_util_posarg(), _solmq_conn_util_sets(), _solmq_conn_util_targets()

### Community 51 - "Store"
Cohesion: 0.14
Nodes (10): Store, StoreSecret, StoreSources, TestStoreSecretParses(), TestStoreSecretNilSafe(), checkStoreDefinition(), createdRole(), checkStoreFiles() (+2 more)

### Community 52 - "Context"
Cohesion: 0.22
Nodes (13): checkContainerStores(), checkContainerTarget(), checkDocker(), checkExtraHosts(), checkPodman(), checkRestart(), checkTargets(), credentialsWired() (+5 more)

### Community 54 - "Application"
Cohesion: 0.11
Nodes (39): Application(), blockKeys(), buildRich(), lineDiff(), renderLeaderFixture(), TestApplicationBlockScalarPassthrough(), TestApplicationConfigImport(), TestApplicationEmitsExactlyTheToolManagedKeys() (+31 more)

### Community 55 - "instanceSession"
Cohesion: 0.08
Nodes (39): anyIndex(), configuredInstanceName(), engineNames(), instanceCandidates(), instanceCommand(), instanceNamespace(), instanceNoun(), isIndex() (+31 more)

### Community 56 - "certfixture.go"
Cohesion: 0.14
Nodes (19): Key, Option, params, Trusted, AsCA(), Cert, JKS(), KeyEC() (+11 more)

### Community 57 - "renderCommandsDoc"
Cohesion: 0.24
Nodes (10): abbrevFlagByShort(), abbrevTable(), addTargetAbbreviations(), countCells(), modeledAbbreviations(), renderedAbbreviations(), TestAbbreviationDocCoversModel(), TestAbbreviationDocTableShape() (+2 more)

### Community 58 - "verbUsage"
Cohesion: 0.16
Nodes (27): assertHelpWidth(), assertNoAliases(), TestCommandsModelMatchesUsage(), TestInvocationTargetArgs(), TestVerbUsagePages(), flagEntries(), flagsLine(), flagSpan() (+19 more)

### Community 59 - "maven_test.go"
Cohesion: 0.23
Nodes (36): TestDownloadMQOmitsAgainstTheDeployedLine(), TestDownloadSyslogEncoderFollowsConnectorLine(), metadataURL(), pomURL(), resolveClosure(), assertClosure(), dep(), metaXML() (+28 more)

### Community 60 - "write"
Cohesion: 0.11
Nodes (42): TestLifecycleVerbsActInPlace(), podmanEnv(), podmanEnvChained(), podmanEnvSudo(), podmanQuadletHome(), TestAllowCommandFlagRepeatableThreadsToRunner(), TestDeployDockerPreflightFailureStopsBeforeWrite(), TestDeployDockerRefusesAMissingStoreFile() (+34 more)

### Community 61 - "Findings by area"
Cohesion: 0.12
Nodes (17): build, CR-0001 [minor] [new] remove on docker and podman needs a fully valid spec, so a broken workflow file blocks teardown, CR-0002 [minor] [new] Platform orchestration is three hand-sequenced pipelines in cmd, and their step order differs, CR-0003 [nit] [new] actTargets doc comment sits above the actionOpts type, CR-0004 [nit] [new] status takes its clock from time.Now() instead of the injected app clock, CR-0041 [major] [new] The kubernetes libs.download init container fetches jars with wget, with no checksum and with http accepted, CR-0042 [minor] [new] No artifact states a read-only root or a network mode, and DESIGN does not say the root must stay writable, CR-0043 [minor] [new] Quadlet values are written without percent escaping (+9 more)

### Community 63 - "mq"
Cohesion: 0.11
Nodes (17): channel, cipher, conn-name, key-alias, keystore, password-env, queue, queue-manager (+9 more)

### Community 64 - "TestValidateReadsWhatDeployReads"
Cohesion: 0.16
Nodes (21): DER(), Issue(), TrustStorePKCS12(), Validity(), writeExampleStores(), TestCheckExistingStore(), TestCheckExistingStoreFromOpenSSL(), TestResolvePodmanFilesOpensExistingStores() (+13 more)

### Community 65 - "Resolver"
Cohesion: 0.11
Nodes (35): DockerExisting, DockerStore, PodmanFile, StoreBuild, StoreUse, b64(), TestResolvePodmanFiles(), kubeStoresSizeError() (+27 more)

### Community 66 - "mq"
Cohesion: 0.11
Nodes (17): channel, cipher, conn-name, key-alias, keystore, password-env, queue, queue-manager (+9 more)

### Community 67 - "runner_test.go"
Cohesion: 0.05
Nodes (93): Contract, InstallScript(), KubernetesProbes(), PodmanDeploy(), PodmanSecretCreate(), Preflight(), RunStatusScript(), approve() (+85 more)

### Community 68 - "rootless_test.go"
Cohesion: 0.29
Nodes (13): testHost(), useHost(), TestSessionRootless(), linuxHost(), runPodmanVerb(), TestDeployPodmanRootlessLinger(), TestPodmanRootfulRule(), TestPodmanRunAsAgainstTheSubIDRanges() (+5 more)

### Community 69 - "time.Time"
Cohesion: 0.12
Nodes (19): ApplyStats(), connectorIndex(), digestFrom(), engineComponents(), exitCode(), instanceFromInspect(), instanceFromPod(), ParseImageDigest() (+11 more)

### Community 70 - "statusreport/render.go"
Cohesion: 0.17
Nodes (22): appendField(), deriveStatusPassword(), DockerStorePlaceholders(), TestDockerStorePlaceholders(), View, groupOf(), JSON(), namespaceScope() (+14 more)

### Community 71 - "checkLibs"
Cohesion: 0.31
Nodes (4): 4. Kubernetes, checkLibs(), checkQuantity(), checkRetiredCreateNames()

### Community 72 - "os.File"
Cohesion: 0.12
Nodes (8): resolveVerb(), runHelp(), usage(), enableVirtualTerminal(), call, fakeRunner, routeRunner, splitRunner

### Community 73 - "solmq-conn-util configuration reference"
Cohesion: 0.12
Nodes (17): 1. env.yaml layout, 2. Workflow discovery, 3. Variable expansion, 5. Connections, 7.1 The reserved status account, 7. Connector defaults, 8. Image, timezone and JVM options, 9.1 Keys common to every platform (+9 more)

### Community 74 - "main_test.go"
Cohesion: 0.05
Nodes (61): assertSameNameSet(), canIAsked(), indexOfCall(), keySet(), nameSet(), newPipeReader(), newTargetRunner(), podListJSON() (+53 more)

### Community 75 - "ParseWorkflow"
Cohesion: 0.12
Nodes (19): extraKeyNames(), extraValue(), TestMisplacedEnvTransformsCoversLeaderSession(), TestParseDefaultsCapturesExtraKeys(), TestParseWorkflowCapturesExtraKeys(), TestParseWorkflowExtraKeysFollowAliasesAndMergeKeys(), TestParseWorkflowTypeErrorInsideASideStillNamesTheLine(), ParseWorkflow() (+11 more)

### Community 76 - "Writer"
Cohesion: 0.33
Nodes (3): TestWriterLineIndent(), TestWriterRawPassthrough(), Writer

### Community 77 - "support_test.go"
Cohesion: 0.16
Nodes (9): TestAbbreviationDocInSync(), normLF(), TestCommandsDocInSync(), mustNotice(), TestParityDocMatchesTheSharedBody(), TestSupportNoticeInGeneratedDocs(), TestSupportNoticeInGeneratorPage(), TestSupportNoticeInHandWrittenDocs() (+1 more)

### Community 78 - "libs/image.go"
Cohesion: 0.15
Nodes (13): connectorRelease(), imageNameTag(), releaseTag(), TestConnectorRelease(), TestEmbeddedListsTable(), TestImageNameTag(), TestValidateImageVersionQualifiers(), trimJarClassifier() (+5 more)

### Community 79 - "Model"
Cohesion: 0.14
Nodes (19): acc, Binder, Binding, JMSBinding, MQBinder, Session, SolaceBinder, SolaceBinding (+11 more)

### Community 80 - "conventions"
Cohesion: 0.14
Nodes (14): conventions, CR-0049 [minor] [new] The README quick start validates and deploys a sample that ships none of the four PKCS12 stores its env.yaml selects, CR-0050 [minor] [new] Messages, the starter files and the generator page point to a user guide that does not exist, CR-0051 [minor] [new] The shipped env.yaml and configuration.md describe behaviour that was removed, CR-0052 [minor] [new] Tests and docs cite the deleted review ledger, stage labels and numbered rules that no file defines, CR-0053 [minor] [new] Two validate messages and the four starter workflow files carry non-ASCII characters, CR-0054 [minor] [new] docs/test.md carries no support notice and the list that enforces it is explicit, so a new doc is exempt, CR-0055 [minor] [new] The README says every artifact runs non-root; run-as image runs the image's own user (+6 more)

### Community 81 - "testing.T"
Cohesion: 0.05
Nodes (73): run(), manyWorkflowsDir(), TestAllowCommandFlagRejectedOnGenerateAndValidate(), TestExamplesDefaultDir(), TestExamplesWriteSkipForceThenGenerate(), TestExitCodeContract(), TestGenerateConfigEmitWriteError(), TestGenerateConfigStdoutAndFileMatch() (+65 more)

### Community 82 - "resolveStatusPassword"
Cohesion: 0.20
Nodes (14): SecretRef, derivedPW(), kvRefs(), TestResolveCredentials(), TestResolveStatusPasswordEmptyEnvFallsBackToRand(), TestResolveStatusPasswordEnvOverride(), TestResolveStatusPasswordFixedRand(), TestResolveStatusPasswordIsDerivedFromTheCredentialsAndName() (+6 more)

### Community 83 - "maven.go"
Cohesion: 0.13
Nodes (36): imageSatisfies(), acceptDependency(), compareVersions(), compareVersionSegment(), coordKey(), extractProperties(), fetchMetadataXML(), fetchPOM() (+28 more)

### Community 85 - "rawDefaults"
Cohesion: 0.12
Nodes (20): The spec generator (`solmq-conn-util-generator.html`), defaultsFromRaw(), Security, nodePtr(), presentBlock(), TestUserSecretLiteralAndEnv(), Syslog, checkSyslog() (+12 more)

### Community 86 - "solmq-conn-util operations reference"
Cohesion: 0.12
Nodes (17): 10. download jar, 11. What gets generated, 12. Shell completion, 2. validate, 3. generate, 5. remove, 7.1 Container view, 7.2 Application view (+9 more)

### Community 87 - "libs.go"
Cohesion: 0.11
Nodes (19): defaultClient(), downloadOne(), downloadWithVerification(), fetchSHA1Sidecar(), Input, Report, isRedirectStatus(), parseSHA1Sidecar() (+11 more)

### Community 88 - "Solace PubSub+ Connector for IBM MQ — Configuration Guide"
Cohesion: 0.12
Nodes (15): 11. Spring SSL Bundles, 13. Logging, 14. JVM System Properties, 15. Environment Variable Overrides, 3. Spring Cloud Stream — Binders, 4. Spring Cloud Stream — Bindings (Workflows), 5. JMS Binder Options, 8. Solace Connector — Workflow Configuration (+7 more)

### Community 89 - "Side"
Cohesion: 0.10
Nodes (21): fixedLeaderNames(), TLSConfig, TestLeaderElectionEffectiveMode(), TestTLSConfigStoreLookup(), applyDest(), Side, TestSideUsernameSecretBothSystems(), checkCreatedSelection() (+13 more)

### Community 90 - "solaceSide"
Cohesion: 0.21
Nodes (21): TestBuildCarriesEachWorkflowsTransformBlocks(), binderOfKind(), extraWF(), TestBuildCarriesExtraKeysOntoBothBinders(), TestBuildDropsExtraKeysTheToolManages(), TestBuildMergesExtraKeysAcrossSidesOfOneBinder(), TestBuildMQDefaultsOverriddenByConnection(), TestBuildNestedExtraKeyThroughSharedConnRefIsQuiet() (+13 more)

### Community 91 - "decodeCreate"
Cohesion: 0.24
Nodes (6): decodeCreate(), TestCredCreateRemovedKeys(), CredCreate, CredentialsSecret, StoreCreate, StoresSecret

### Community 92 - "solmq-conn-util troubleshooting"
Cohesion: 0.22
Nodes (9): Contents, Passthrough keys, Platforms, Secrets and credentials, solmq-conn-util troubleshooting, Status, logs and cli, TLS, Upgrading from an earlier release (+1 more)

### Community 93 - "vt_windows.go"
Cohesion: 0.22
Nodes (3): fileOwner(), fileOwner(), enableVirtualTerminal()

### Community 94 - "Expand"
Cohesion: 0.21
Nodes (16): Expand(), lookupOf(), TestExpandBareDollarVarUntouched(), TestExpandBracedVar(), TestExpandCredentialFieldLeftAlone(), TestExpandDefaultsConnectionsMapEntry(), TestExpandDefaultVarSetUsesValue(), TestExpandDefaultVarUnsetUsesDefault() (+8 more)

### Community 95 - "stores"
Cohesion: 0.16
Nodes (15): pkcs12, existing, password-env, existing, password-env, existing, password-env, existing (+7 more)

### Community 96 - "buildLeaderElection"
Cohesion: 0.11
Nodes (22): leaderNameFn, buildLeaderElection(), dropManaged(), propsNode(), TestBuildLeaderElection(), TestBuildLeaderElectionSessionPassthroughCollision(), TestBuildSolaceBinderPassesValidateCertificateThrough(), TestFormatScalarQuoting() (+14 more)

### Community 98 - "SolaceProps"
Cohesion: 0.28
Nodes (13): SolaceProps(), defaults(), existing(), keys(), TestSolacePropsAlwaysWritePKCS12(), TestSolacePropsSkipsSecretRefWhenNothingSelected(), TestSolacePropsSkipsUnconfiguredStore(), TestSolacePropsStorePasswordIsPlaceholderNeverLiteral() (+5 more)

### Community 100 - "encoding/json.RawMessage"
Cohesion: 0.18
Nodes (12): applyConnections(), detailError(), kubeItems(), podComponents(), podMatchesImage(), walkBindings(), IsUp(), healthNode (+4 more)

### Community 101 - "Critical review - solmq-conn-util"
Cohesion: 0.15
Nodes (13): Accepted (not re-litigated), Coverage, CR-0062 [minor] [new] kubernetes restart after stop reports ok while no replica runs, CR-0063 [minor] [new] status --all --details reads kubectl top output as four columns, but --all-namespaces adds a fifth, CR-0064 [minor] [new] kubernetes status strings skip the control-character filter the docker and podman path applies, CR-0065 [minor] [new] The init-container download names its file after the raw URL, query string included, CR-0066 [minor] [new] A repeat podman remove fails at systemctl stop once the unit is gone, Critical review - solmq-conn-util (+5 more)

### Community 102 - "solmq-conn-util design notes"
Cohesion: 0.18
Nodes (11): 10. Status, logs and cli, 11. download jar, 13. Open questions against the 3.2.4 reference, 1. Architecture, 2. CLI, 5. Docker, 6. Podman, 8. TLS (+3 more)

### Community 103 - "Platform parity: solmq-conn-util and solace-util"
Cohesion: 0.40
Nodes (5): Decisions, Divergences, Inherent differences, Platform parity: solmq-conn-util and solace-util, Runner seams

### Community 104 - "TestAliasDeclarationsFollowTheSharedRules"
Cohesion: 0.60
Nodes (4): newTargetAbbrev(), newCommandAbbrev(), newPlatformAbbrev(), TestAliasDeclarationsFollowTheSharedRules()

### Community 105 - "ParseApplication"
Cohesion: 0.10
Nodes (32): bindingLine(), ObjectExists(), ParseApplication(), ParsePods(), SecretDataKeys(), splitKV(), degradedOf(), keys() (+24 more)

### Community 106 - ".add"
Cohesion: 0.34
Nodes (13): YAMLKind(), checkContentType(), checkMisplacedTransform(), checkPayloadBlock(), checkTransform(), checkTransformEnabled(), checkTransformExpressions(), checkTransformHeaders() (+5 more)

### Community 107 - "Getting started with solmq-conn-util"
Cohesion: 0.25
Nodes (8): 1. Install, 2. Write a spec, 3. Validate and preview, 4. Add a platform section, 5. Deploy, 6. Check, read logs, tear down, Getting started with solmq-conn-util, Where next

### Community 108 - "yw"
Cohesion: 0.29
Nodes (14): blockIndicator(), Node(), q(), renderBundles(), renderCloudStream(), renderConnector(), renderContainer(), renderLeaderElection() (+6 more)

### Community 109 - "libs/image_test.go"
Cohesion: 0.26
Nodes (13): loadImageLibs(), splitJarBasename(), TestEmbeddedListsMatchTheirConnectorLine(), TestEmbeddedOmitListFullyParses(), TestImageSatisfies(), TestLoadImageLibsBadPathIsError(), TestLoadImageLibsEmbeddedDefault(), TestLoadImageLibsSkipsCommentsAndBlankLines() (+5 more)

### Community 110 - "mq"
Cohesion: 0.17
Nodes (12): connections, mq-archive, prod-solace, mq, channel, cipher, conn-name, password-env (+4 more)

### Community 111 - "Decisions on the 2026-11-11 critical review"
Cohesion: 0.17
Nodes (10): A new generator page, Consequences to check before the work starts, Decisions, Decisions on the 2026-11-11 critical review, Planned work the report does not hold, Shared module, Stale objects after a config change, Steps the owner runs (+2 more)

### Community 112 - "Podman"
Cohesion: 0.26
Nodes (12): applyDockerDefaults(), applyPodmanDefaults(), Deployment, Docker, ImagePullSecret, LibsMount, Podman, Quadlet (+4 more)

### Community 113 - ".stop"
Cohesion: 0.16
Nodes (13): All commands, Command tree, Exit codes, Flags, Platform resolution, solmq-conn-util command reference, 1. Commands, 4. deploy (+5 more)

### Community 114 - "builtinList"
Cohesion: 0.31
Nodes (7): builtinList(), listRanges(), omitListProvenance(), TestBuiltinList(), TestBuiltinListPicksTheNearestLine(), TestEmbeddedListRange(), embeddedList

### Community 115 - "GenerateDocker"
Cohesion: 0.14
Nodes (24): Mount, mount, Request, Resolver, shippedExamplesRequest(), TestEnvCreatedStoreExamplesValidWhenUncommented(), TestEnvExtraHostsAndResourcesExamplesValidWhenUncommented(), TestEnvExtraKeysExampleValidWhenUncommented() (+16 more)

### Community 116 - "gen_extra_test.go"
Cohesion: 0.10
Nodes (46): File, Config(), issuesContain(), synthTLSWorkflowFiles(), synthWorkflowFiles(), TestConfigCarriesExtraKeysEndToEnd(), TestConfigCarriesSecurityUserRoles(), TestConfigNoSecretsLeak() (+38 more)

### Community 117 - "checkKube"
Cohesion: 0.24
Nodes (10): badAffinityNode(), checkImagePull(), checkKube(), checkNodeSelector(), checkSecretName(), checkSpreadAndAffinity(), checkTolerations(), isLabelKey() (+2 more)

### Community 118 - "CommandRules"
Cohesion: 0.33
Nodes (5): 3. Deploy execution, CommandRules(), TestCommandGuardAccepts(), TestCommandGuardMessages(), TestCommandRulesPerPlatform()

### Community 119 - "cicd"
Cohesion: 0.25
Nodes (8): cicd, CR-0034 [minor] [new] tag.yml lacks the template's tag-format check and latest handling, so any v* tag publishes as Latest, CR-0035 [minor] [new] CI runs all scan where the contract and the template say all cov scan, and tag.yml's header still lists cov, CR-0036 [minor] [new] The dev scripts are behind their contract: no race detector, no cov-queued skip, gofmt taken from PATH, CR-0037 [minor] [new] Local gates build the sibling checkout through go.work while CI builds the pin, and this repo's docs do not say so, CR-0038 [minor] [new] Dependabot covers GitHub Actions only and no scan is scheduled, so module advisories surface at tag time, CR-0039 [minor] [new] The release version stamp comes from git describe, not from the tag being released, CR-0040 [nit] [new] dev.sh takes the host OS from uname, which is not a GOOS under Git Bash

### Community 120 - "renderShapes"
Cohesion: 0.35
Nodes (9): 7. Container posture, renderAll(), renderShapes(), TestArtifactsCarryNoWideningTokens(), TestArtifactsStateTheirPosture(), TestQuadletKeysAreWithinTheFloor(), TestRunAsOfRefusesWhatValidateRefuses(), TestSecretTargetsAreAbsolutePaths() (+1 more)

### Community 121 - "solmq-conn-util abbreviations"
Cohesion: 0.33
Nodes (6): Flag abbreviations, Notes, Platform abbreviations, solmq-conn-util abbreviations, Target abbreviations, Verb abbreviations

### Community 122 - "Build"
Cohesion: 0.07
Nodes (34): Model, Opts, secretFn, appendPassthrough(), applyStatusAccess(), binderOwner(), Build(), buildBundle() (+26 more)

### Community 123 - "4. Workflow files"
Cohesion: 0.22
Nodes (9): 4.1 Top-level keys, 4.2 `solace:` side, 4.3 `mq:` side, 4.4 Reusing a connection (`conn-ref`), 4.5 Binders and durable names, 4.6 Passthrough keys, 4.7 Destination rules, 4.8 Transforms (+1 more)

### Community 124 - "GenerateKubernetes"
Cohesion: 0.18
Nodes (12): KubeOpts, SecretProbe, TestSelectedStoreIsTheRequestOnKubernetes(), GenerateKubernetes(), kubeConfigMapSizeError(), secretProbes(), syslogXML(), TestKubeConfigMapSizeError() (+4 more)

### Community 125 - "solace"
Cohesion: 0.22
Nodes (9): REAPPLY_SUBSCRIPTIONS, solace, api-properties, client-username, host, key-alias, keystore, msg-vpn (+1 more)

### Community 126 - "leader-election"
Cohesion: 0.22
Nodes (9): back-off-initial-interval, back-off-max-interval, back-off-multiplier, max-attempts, leader-election, conn-ref, fail-over, mode (+1 more)

### Community 127 - "17. Framework Overrides and Other Settings Outside the Metadata"
Cohesion: 0.25
Nodes (8): 17.1 Framework default overrides, 17.2 Connector id and log rate limiting, 17.3 JMS listener receive timeout, 17.4 Launcher settings (`loader.*`), 17.5 Profiles and logback variables, 17.6 `endpoint-access.custom-filters`, 17.7 Keys not enumerated here, 17. Framework Overrides and Other Settings Outside the Metadata

### Community 128 - "6. TLS stores"
Cohesion: 0.40
Nodes (5): 6.1 Existing stores, 6.2 Created stores, 6.3 Certificate validation, 6.4 Rotating a store, 6. TLS stores

### Community 129 - "YAML & Spring Boot Essentials (For Non-Spring Users)"
Cohesion: 0.25
Nodes (8): Converting YAML Keys to Environment Variables, Property Placeholders (`${}`), Property Precedence (Highest → Lowest), Relaxed Binding (kebab-case vs camelCase), Single Binder vs Multi-Binder Syntax, The `undefined` Binder, YAML Indentation, YAML & Spring Boot Essentials (For Non-Spring Users)

### Community 130 - "kubernetes"
Cohesion: 0.25
Nodes (8): create, kubernetes, command, secrets, service, credentials, enabled, port

### Community 132 - "quality"
Cohesion: 0.40
Nodes (5): CR-0026 [minor] [new] Output goes to process-wide os.Stdout and os.Stderr; tests swap them without defer and none runs in parallel, CR-0027 [nit] [new] Small helpers are defined more than once, CR-0028 [nit] [new] checkSecretName's doc comment sits above checkJavaOptions, CR-0029 [nit] [new] Two package-level variables in libs are test seams written at run time, quality

### Community 133 - "expandValue"
Cohesion: 0.70
Nodes (4): expandMap(), expandString(), expandValue(), Expander

### Community 134 - "TestSanitizeAndIsTCPS"
Cohesion: 0.50
Nodes (4): TestSanitizeAndIsTCPS(), isTCPS(), sanitize(), assignBinderNames()

### Community 135 - "PodmanSecretStoreName"
Cohesion: 0.18
Nodes (12): TestPodmanFileSecretNames(), TestPodmanUnitStoreSecrets(), PodmanFileSecretNames(), podmanSecretRefs(), PodmanSecretStoreName(), PodmanStoreSecretName(), PodmanUnitStoreSecrets(), toPodmanMount() (+4 more)

### Community 136 - "solmq-conn-util -- development guide"
Cohesion: 0.50
Nodes (4): Build, Release checklist, Release (CI), solmq-conn-util -- development guide

### Community 137 - "validate_extra_test.go"
Cohesion: 0.14
Nodes (29): connDefaults(), kubeNoSecrets(), TestBinderIdentityUsesTheCredentialPair(), TestClusterOnlyStoreNeedsAHostSource(), TestConnectionDefinitionValidation(), TestConnRefSolaceTopicSourceIsError(), TestConnRefStrictOnlyDestination(), TestConnRefUnknownAndSystemMismatch() (+21 more)

### Community 138 - "deployment"
Cohesion: 0.29
Nodes (7): name, namespace, replicas, resources, deployment, cpu, memory

### Community 139 - "JavaOptions"
Cohesion: 0.33
Nodes (5): JavaOptions, checkKubeExtraHosts(), Instance, ExtraHost, rawEnv

### Community 140 - "Port"
Cohesion: 0.33
Nodes (4): checkPortRange(), checkPorts(), Port, Service

### Community 141 - "dockerHostChecks"
Cohesion: 0.47
Nodes (6): dockerHostChecks(), missingStoreFiles(), mountChecks(), TestMountChecksLabelEachPathByItsKey(), DockerPlan, HostMount

### Community 142 - "Verification Checklist"
Cohesion: 0.33
Nodes (6): 1. Mechanical diff against the bundled property catalog (recommended), 2. Live actuator introspection (verifies the JSON samples in [Section 12](#12-spring-actuator--management-endpoint)), 3. GitHub source spot-check, 4. Transform-expression smoke test (for [Section 8](#8-solace-connector--workflow-configuration)), Verification Checklist, What to update after verifying

### Community 143 - "docker"
Cohesion: 0.33
Nodes (6): docker, command, name, ports, project-name, restart

### Community 144 - "SafeToken"
Cohesion: 0.33
Nodes (6): checkSecurityUserRoles(), TestSafeActuatorUser(), TestSafeToken(), TestSafeTokenCharset(), SafeActuatorUser(), SafeToken()

### Community 145 - "auto-complete"
Cohesion: 0.40
Nodes (5): auto-complete, `solmq-conn-util auto-complete bash`, `solmq-conn-util auto-complete fish`, `solmq-conn-util auto-complete powershell`, `solmq-conn-util auto-complete zsh`

### Community 146 - "10. Secrets"
Cohesion: 0.40
Nodes (5): 10.1 Declaring a credential, 10.2 Mount names, 10.3 How each platform delivers them, 10.4 Registry credentials, 10. Secrets

### Community 147 - "resilience"
Cohesion: 0.40
Nodes (5): CR-0022 [major] [new] A folder with no workflow files validates, generates and deploys, CR-0023 [major] [new] download jar drops a dependency's subtree when its POM cannot be fetched and still reports success, CR-0024 [minor] [new] podman deploy removes stale secrets before the new unit is written, and writes the unit in place, CR-0025 [minor] [new] No engine call carries a deadline, resilience

### Community 148 - "tests"
Cohesion: 0.40
Nodes (5): CR-0030 [major] [new] No gate executes the generator page's JavaScript port, CR-0031 [minor] [new] The docs/test.md gate compares three counts and never a test name, CR-0032 [minor] [new] main_test.go holds the tests for six source files, so the test tree does not mirror the source tree, CR-0033 [nit] [new] Tests that need openssl, keytool or sh skip when the tool is absent, in CI too, tests

### Community 149 - "12. Spring Actuator / Management Endpoint"
Cohesion: 0.40
Nodes (5): 12. Spring Actuator / Management Endpoint, Connector Metrics, Sample Responses, Solace Binder Health Statuses, Solace Binder Metrics

### Community 150 - "podman"
Cohesion: 0.40
Nodes (5): podman, command, name, ports, restart

### Community 151 - "LogsArgv"
Cohesion: 0.40
Nodes (5): LogsArgv(), TestLogsArgvPerPlatform(), TestLogsArgvRefusesPreviousOffKubernetes(), TestLogsArgvUnknownPlatform(), LogsOpts

### Community 152 - "10. Solace Connector — Management & Leader Election"
Cohesion: 0.50
Nodes (4): 10. Solace Connector — Management & Leader Election, Active-Standby Configuration, Failover Configuration, Leader Election Mode

### Community 153 - "2. IBM MQ Connection"
Cohesion: 0.50
Nodes (4): 2. IBM MQ Connection, Additional Properties (`additional-properties`), Core Connection Properties, JNDI Configuration (Alternative to Manual)

### Community 154 - "Solace Message Headers Reference"
Cohesion: 0.50
Nodes (4): Header availability in transform expressions, Solace Binder Headers (`solace_scst_*`), Solace Message Headers Reference, Solace Message Headers (`solace_*`)

### Community 155 - "16. Spring Profiles & Config Locations"
Cohesion: 0.67
Nodes (3): 16. Spring Profiles & Config Locations, Config File Locations, Spring Profiles

### Community 156 - "1. Solace Event Broker Connection"
Cohesion: 0.67
Nodes (3): 1. Solace Event Broker Connection, Core Connection Properties, Solace API Properties (`api-properties`)

### Community 157 - "6. JMS Binding-Level Options (Consumer & Producer)"
Cohesion: 0.67
Nodes (3): 6. JMS Binding-Level Options (Consumer & Producer), Consumer Options, Producer Options

### Community 158 - "7. Solace Binding-Level Options (Consumer & Producer)"
Cohesion: 0.67
Nodes (3): 7. Solace Binding-Level Options (Consumer & Producer), Consumer Options, Producer Options

### Community 159 - "checkContainerResources"
Cohesion: 0.67
Nodes (3): checkContainerResources(), noLeftoverVar(), validCPUSet()

## Knowledge Gaps
- **11 isolated node(s):** `github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn`, `NO_COLOR`, `internal/consolidate`, `internal/deploy`, `internal/gen` (+6 more)
  These have ≤1 connection - possible missing edges or undocumented components. (Counts symbols only; 448 node(s) total have ≤1 connection when file, concept and rationale nodes are included.)
- **18 thin communities (<3 nodes) omitted from report** — run `graphify query` to explore isolated nodes.

## Suggested Questions
_Questions this graph is uniquely positioned to answer:_

- **Why does `JKS()` connect `certfixture.go` to `Solace PubSub+ Connector for IBM MQ — Configuration Guide`, `TestValidateReadsWhatDeployReads`, `1. Solace Event Broker Connection`, `storebuild_test.go`?**
  _High betweenness centrality (0.055) - this node is a cross-community bridge._
- **Are the 18 inferred relationships involving `testApp()` (e.g. with `TestLifecycleRolloutWait()` and `TestLifecycleVerbsActInPlace()`) actually correct?**
  _`testApp()` has 18 INFERRED edges - model-reasoned connections that need verification._
- **What connects `github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn`, `NO_COLOR`, `internal/consolidate` to the rest of the system?**
  _11 weakly-connected nodes found - possible documentation gaps or missing edges._
- **Should `.step` be split into smaller, more focused modules?**
  _Cohesion score 0.13012477718360071 - nodes in this community are weakly interconnected._
- **Why does `Solace PubSub+ Connector for IBM MQ — Configuration Guide` connect `Solace PubSub+ Connector for IBM MQ — Configuration Guide` to `YAML & Spring Boot Essentials (For Non-Spring Users)`, `Verification Checklist`, `12. Spring Actuator / Management Endpoint`, `10. Solace Connector — Management & Leader Election`, `2. IBM MQ Connection`, `Solace Message Headers Reference`, `16. Spring Profiles & Config Locations`, `1. Solace Event Broker Connection`, `6. JMS Binding-Level Options (Consumer & Producer)`, `7. Solace Binding-Level Options (Consumer & Producer)`, `17. Framework Overrides and Other Settings Outside the Metadata`?**
  _High betweenness centrality (0.045) - this node is a cross-community bridge._
- **Are the 159 inferred relationships involving `dispatch()` (e.g. with `TestLifecycleRolloutWait()` and `TestLifecycleVerbsActInPlace()`) actually correct?**
  _`dispatch()` has 159 INFERRED edges - model-reasoned connections that need verification._
- **Should `validate_extra_test.go` be split into smaller, more focused modules?**
  _Cohesion score 0.08091908091908091 - nodes in this community are weakly interconnected._