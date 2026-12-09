# Graph Report - solace-ibmmq-connector-helper  (2026-12-09)

## Corpus Check
- 156 files · ~441,474 words
- Verdict: corpus is large enough that graph structure adds value.
- Unclassified: 10 file(s) not represented in the graph (top: (none) 4, .list 3, .graphify-bak 1)

## Summary
- 2975 nodes · 11687 edges · 144 communities (124 shown, 20 thin omitted)
- Extraction: 85% EXTRACTED · 15% INFERRED · 0% AMBIGUOUS · INFERRED: 1756 edges (avg confidence: 0.85)
- Token cost: 17,692 input · 1,241 output

## Graph Freshness
- Built from commit: `eb0f2a19`
- Run `git rev-parse HEAD` and compare to check if the graph is stale.
- Run `graphify update .` after code changes (no API cost).

## Community Hubs (Navigation)
- main.go
- .collectKubernetes
- validate_extra_test.go
- dockergen_test.go
- Config
- runner.go
- checkExtraKeys
- solmq-conn-util test catalogue
- Bash Dev Script Tasks
- PowerShell Dev Script Tasks
- wf
- TestGoldenKubernetesNoSecrets
- completion.go
- testing.T
- ParseWorkflow
- completion_test.go
- removeNamespace
- crypto/x509.Certificate
- runAction
- Cmd
- Go Module Definition
- runner_test.go
- RenderQuadlet
- .Run
- issueWith
- .stop
- Defaults
- main_test.go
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
- Context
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
- Defaults
- ScriptInstalled
- Image
- time.Time
- statusreport/render.go
- statusreport/render_test.go
- Env
- solmq-conn-util configuration reference
- scan_test.go
- podmanDeploy
- Writer
- support_test.go
- libs/image.go
- Model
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
- GenerateDocker
- SolaceProps
- env.yaml
- Expand
- FormatScalar
- solmq-conn-util design notes
- repeatableName
- dispatch
- tailFlag
- TestDownloadSetMapMatchesModel
- SafeToken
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
- Env
- GeneratePodman
- buildLeaderElection
- defsWithStores
- 7. status
- image
- Docker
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
- checkValidatePosture
- kubernetes
- deployment
- connectorRelease
- 9. Platform sections
- WriteFile
- docker
- Input
- podman
- XML
- solmq-conn-util -- development guide
- TestBuildLeaderElectionWarningsReachBuild
- TestRetiredCreateNamesReportedOnlyByValidate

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
10. `wf()` - 49 edges

## Surprising Connections (you probably didn't know these)
- `The spec generator (`solmq-conn-util-generator.html`)` --references--> `Validate()`  [INFERRED]
  docs/DEVELOPMENT.md → internal/gen/gen.go
- `10. Status, logs and cli` --references--> `Attacher`  [INFERRED]
  docs/DESIGN.md → internal/runner/runner.go
- `12. Runner seams` --references--> `ScriptInstalled()`  [INFERRED]
  docs/DESIGN.md → internal/runner/runner.go
- `12. Runner seams` --references--> `RunStatusScript()`  [INFERRED]
  docs/DESIGN.md → internal/runner/runner.go
- `The spec generator (`solmq-conn-util-generator.html`)` --references--> `Run()`  [INFERRED]
  docs/DEVELOPMENT.md → internal/validate/validate.go

## Import Cycles
- None detected.

## Communities (144 total, 20 thin omitted)

### Community 0 - "main.go"
Cohesion: 0.11
Nodes (25): resolveTarget(), absPath(), absResolver(), confirmRemove(), contains(), envPairs(), fileReader(), main() (+17 more)

### Community 1 - ".collectKubernetes"
Cohesion: 0.19
Nodes (11): sortInstances(), confirmInstall(), instanceNames(), markMissing(), quoteAll(), MergeService(), ParseDeployment(), TestParseDeploymentAndService() (+3 more)

### Community 2 - "validate_extra_test.go"
Cohesion: 0.09
Nodes (78): TestCheckContainerCommandUnlistedBinaryRejected(), TestCheckKubeCommandDefaultKubectlUnvalidated(), TestCheckKubeCommandNowValidated(), TestContextAllowCommandsHonored(), TestDerivedNamesMustFitALabel(), TestRetiredCreateNamesNeedAKey(), baseKubeDeploy(), baseKubeService() (+70 more)

### Community 3 - "dockergen_test.go"
Cohesion: 0.08
Nodes (40): CreatedStore, Input, Instance, yw, composeEscape(), composeQuote(), flowList(), Render() (+32 more)

### Community 4 - "Config"
Cohesion: 0.15
Nodes (24): shippedExamplesRequest(), TestEnvCreatedStoreExamplesValidWhenUncommented(), TestEnvExtraHostsAndResourcesExamplesValidWhenUncommented(), TestEnvExtraKeysExampleValidWhenUncommented(), testResolver(), TestShippedExamplesGenerateConfig(), TestWorkflow0TransformExampleValidWhenUncommented(), build() (+16 more)

### Community 5 - "runner.go"
Cohesion: 0.11
Nodes (42): checkImageCommand(), confirmNamespaceRemoval(), ownedNames(), removeNamespace(), firstLine(), probeOperatorSecrets(), 12. Runner seams, canIProbe() (+34 more)

### Community 6 - "checkExtraKeys"
Cohesion: 0.19
Nodes (16): pageKeyList(), TestGeneratorPageKnownKeysInSync(), CanonicalKey(), CredentialKeys(), KnownKeys(), TestCanonicalKey(), TestToolManagedKeysAreSchemaKeys(), ToolManagedKeys() (+8 more)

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
Cohesion: 0.12
Nodes (44): postureConn(), postureIssues(), postureSolace(), TestValidatePostureBinderConflict(), TestValidatePostureConnectionWarnsOnceWithReach(), TestValidatePostureInlineSide(), TestValidatePostureSession(), connDefaults() (+36 more)

### Community 11 - "TestGoldenKubernetesNoSecrets"
Cohesion: 0.18
Nodes (24): The spec generator (`solmq-conn-util-generator.html`), configMapDoc(), deploymentDoc(), dirReader(), envWithKube(), envWithKubeNoSyslog(), itoa(), lineDiff() (+16 more)

### Community 12 - "completion.go"
Cohesion: 0.20
Nodes (28): aliasPattern(), bashQuote(), completionFlags(), completionVerbs(), fishFlagSpec(), fishQuote(), fishSeenNames(), flagAliases() (+20 more)

### Community 13 - "testing.T"
Cohesion: 0.04
Nodes (88): mustWrite(), TestWorkflowExamplesMatchGoldenSpecs(), TestWriteCreatesSkipsForces(), TestWriteMkdirError(), Write(), TestGeneratorPageSelfTestNormalizesEmptyFindings(), TestContainerPathAndFileNameAgree(), TestStoreConfigured() (+80 more)

### Community 14 - "ParseWorkflow"
Cohesion: 0.06
Nodes (50): checkCreateBlock(), checkExistingBlock(), checkKeyEntry(), checkStoreBlock(), defaultsFromRaw(), Security, StoreSources, isNull() (+42 more)

### Community 15 - "completion_test.go"
Cohesion: 0.15
Nodes (23): completionShells(), assertShellSafeName(), assertStrings(), between(), downloadJarTarget(), firstLineContaining(), hasWord(), linesContaining() (+15 more)

### Community 17 - "removeNamespace"
Cohesion: 0.20
Nodes (14): nsItemJSON(), nsList(), TestNamespaceOccupantsAreSortedAndLabelled(), TestNamespaceOccupantsRejectsUnreadableOutput(), TestNamespaceOccupantsRules(), TestRemoveNamespaceEmptyPromptsSeparately(), TestRemoveNamespaceNonTTYFailsFastNamingTheFlag(), TestRemoveNamespaceOccupiedLeavesItAlone() (+6 more)

### Community 18 - "crypto/x509.Certificate"
Cohesion: 0.10
Nodes (32): readJKS(), SniffJKS(), build(), certAlias(), day(), dedupe(), encryptedKey(), entry() (+24 more)

### Community 19 - "runAction"
Cohesion: 0.29
Nodes (19): runLifecycle(), runLogs(), allowCommandFlag(), collectFlagsAndDirs(), downloadDeployedImage(), envFlag(), flagExit(), loadEnvFile() (+11 more)

### Community 21 - "Cmd"
Cohesion: 0.13
Nodes (12): clearScreen(), enableVirtualTerminal(), How the suite is built, applyCmdEnv(), applyCmdInput(), resolveArgv0(), regularFile(), TestHelperProcess() (+4 more)

### Community 23 - "runner_test.go"
Cohesion: 0.12
Nodes (61): isClusterDefault(), isOurs(), cpusetMax(), currentUserName(), subIDCount(), subIDsFromFiles(), subIDWarnings(), fakeHostFiles() (+53 more)

### Community 24 - "RenderQuadlet"
Cohesion: 0.13
Nodes (23): leaderLabels(), RenderQuadlet(), seconds(), secretMount(), systemdEnv(), fullInput(), minimalInput(), syslogInput() (+15 more)

### Community 25 - ".Run"
Cohesion: 0.13
Nodes (8): PodmanSecretCreate(), TestPodmanSecretCreateRejectsUnsafeCommand(), TestPodmanSecretCreateRemovesThenCreatesValueOnStdin(), TestPodmanSecretCreateReplacesInOneCall(), TestPodmanSecretCreateReportsCreateFailure(), TestPodmanSecretCreateSkipsCreateWhenRmFails(), fakeRunner, liveRunner

### Community 26 - "issueWith"
Cohesion: 0.14
Nodes (28): extraMQ(), extraSolace(), runExtra(), siteIssues(), TestConnRefSideRejectsExtraKeys(), TestExtraKeysCheckedOnConnectionsSessionAndDefaults(), TestExtraKeysCipherSuiteClashesWithCipher(), TestExtraKeysCredentialSpellingIsAnError() (+20 more)

### Community 27 - ".stop"
Cohesion: 0.19
Nodes (15): newPipeReader(), progressErase(), TestNewProgressPicksOneRendering(), TestProgressOffAndNilWriteNothing(), TestProgressPauseHandsBackTheStream(), TestProgressSpinnerGoroutineAdvancesAndCountsSeconds(), TestProgressSpinnerNeverExceedsOneRow(), TestProgressSpinnerRewritesOneLineAndErases() (+7 more)

### Community 28 - "Defaults"
Cohesion: 0.12
Nodes (30): leaderMode(), synthWorkflows(), Defaults, Workflow, inlineSession(), leaderConnRef(), postureSites(), checkAllExtraKeys() (+22 more)

### Community 29 - "main_test.go"
Cohesion: 0.05
Nodes (77): run(), captureStdout(), containsToken(), manyWorkflowsDir(), TestAbsPath(), TestAllowCommandFlagRejectedOnGenerateAndValidate(), TestAutoCompleteDispatchPrintsScript(), TestExamplesDefaultDir() (+69 more)

### Community 30 - "4. Workflow files"
Cohesion: 0.22
Nodes (9): 4.1 Top-level keys, 4.2 `solace:` side, 4.3 `mq:` side, 4.4 Reusing a connection (`conn-ref`), 4.5 Binders and durable names, 4.6 Passthrough keys, 4.7 Destination rules, 4.8 Transforms (+1 more)

### Community 31 - "statusreport.go"
Cohesion: 0.07
Nodes (40): ApplyTop(), heapValue(), parseHeap(), TestApplyTop(), withUsed(), stateCell(), Banner(), banner() (+32 more)

### Community 32 - "deploy_test.go"
Cohesion: 0.05
Nodes (81): Input, Instance, KV, PullSecret, StoreFile, storeItem, storeSource, yw (+73 more)

### Community 43 - "Runner"
Cohesion: 0.26
Nodes (21): actDocker(), actKubernetes(), actPodman(), emit(), errExit(), failAll(), failFast(), genConfig() (+13 more)

### Community 44 - "storebuild_test.go"
Cohesion: 0.16
Nodes (43): CA(), KeyPKCS8(), PEM(), Validity(), TestCheckExistingStoreFromOpenSSL(), createdCA(), createdEnv(), hasIssue() (+35 more)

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
Cohesion: 0.23
Nodes (10): KubeOpts, SecretProbe, secretProbes(), TestKubernetesDeployApplyOnStdin(), TestKubernetesRejectsUnsafeCommand(), TestKubernetesRemoveUsesDeleteVerb(), TestKubernetesUnknownAction(), checkRetiredCreateNames() (+2 more)

### Community 49 - "Command Reference Details"
Cohesion: 0.10
Nodes (21): cli, Command details, deploy, download, examples, generate, help, logs (+13 more)

### Community 50 - "Golden Bash Completion"
Cohesion: 0.39
Nodes (8): solmq-conn-util.bash script, _solmq_conn_util(), _solmq_conn_util_flag_arg(), _solmq_conn_util_flags(), _solmq_conn_util_paths(), _solmq_conn_util_posarg(), _solmq_conn_util_sets(), _solmq_conn_util_targets()

### Community 51 - "Model"
Cohesion: 0.12
Nodes (19): acc, Binder, JMSBinding, MQBinder, SolaceBinder, SolaceBinding, appendPassthrough(), binderOwner() (+11 more)

### Community 52 - "Context"
Cohesion: 0.09
Nodes (32): ParseRunAs(), parseRunAsID(), TestDefaultRunAsIsNonRootAndParses(), TestParseRunAs(), badAffinityNode(), checkContainerStores(), checkContainerTarget(), checkDocker() (+24 more)

### Community 54 - "Application"
Cohesion: 0.10
Nodes (39): Opts, Build(), TestApplyStatusAccessCarriesOperatorRoles(), TestApplyStatusAccessExposureIsFixed(), TestBuildCreatedStores(), TestBuildLeaderElectionSharesBinderSecretNames(), TestBuildMQKeystoreOnlyBundle(), TestBuildMQmTLSBundle() (+31 more)

### Community 55 - "instanceSession"
Cohesion: 0.13
Nodes (31): anyIndex(), configuredInstanceName(), engineNames(), instanceCandidates(), instanceNoun(), isIndex(), kubeDiscovery(), namedInstance() (+23 more)

### Community 56 - "certfixture.go"
Cohesion: 0.11
Nodes (29): Key, Option, params, Trusted, AsCA(), DER(), Cert, Issue() (+21 more)

### Community 57 - "renderCommandsDoc"
Cohesion: 0.24
Nodes (10): abbrevFlagByShort(), abbrevTable(), addTargetAbbreviations(), countCells(), modeledAbbreviations(), renderedAbbreviations(), TestAbbreviationDocCoversModel(), TestAbbreviationDocTableShape() (+2 more)

### Community 58 - "verbUsage"
Cohesion: 0.18
Nodes (26): assertHelpWidth(), assertNoAliases(), TestCommandsModelMatchesUsage(), TestInvocationTargetArgs(), TestVerbUsagePages(), flagEntries(), flagsLine(), flagSpan() (+18 more)

### Community 59 - "maven_test.go"
Cohesion: 0.22
Nodes (37): TestDownloadMQOmitsAgainstTheDeployedLine(), TestDownloadSyslogEncoderFollowsConnectorLine(), TestDownloadSyslogWithNoReleaseOnTheLineIsSystemic(), metadataURL(), pomURL(), resolveClosure(), assertClosure(), dep() (+29 more)

### Community 60 - "write"
Cohesion: 0.06
Nodes (62): TestLifecycleVerbsActInPlace(), TestLifecycleVerbsRefuseBeforeActing(), downloadEnvWithImage(), podmanEnv(), podmanEnvSudo(), podmanQuadletHome(), TestAllowCommandFlagBadValueExitsUsageError(), TestAllowCommandFlagRepeatableThreadsToRunner() (+54 more)

### Community 61 - "decodeCreate"
Cohesion: 0.20
Nodes (8): decodeCreate(), TestCredCreateRemovedKeys(), CredCreate, CredentialsSecret, Deployment, StoreCreate, StoresSecret, Toleration

### Community 63 - "parse_test.go"
Cohesion: 0.12
Nodes (25): EngineNamesByImage(), ObjectExists(), ParseApplication(), ParsePods(), SecretDataKeys(), splitKV(), keys(), TestEngineNamesByImage() (+17 more)

### Community 64 - "libs/image_test.go"
Cohesion: 0.29
Nodes (12): loadImageLibs(), splitJarBasename(), TestEmbeddedListsMatchTheirConnectorLine(), TestEmbeddedOmitListFullyParses(), TestLoadImageLibsBadPathIsError(), TestLoadImageLibsEmbeddedDefault(), TestLoadImageLibsSkipsCommentsAndBlankLines(), TestLoadImageLibsSkipsUnsplittableLineWithoutFailing() (+4 more)

### Community 65 - "Resolver"
Cohesion: 0.10
Nodes (36): DockerExisting, DockerStore, PodmanFile, StoreBuild, StoreUse, TestResolvePodmanFilesOpensExistingStores(), b64(), TestResolvePodmanFiles() (+28 more)

### Community 67 - "ScriptInstalled"
Cohesion: 0.15
Nodes (13): ExecArgv(), InstallScript(), RunStatusScript(), TestExecArgvPerPlatform(), TestExecArgvRefusesATTYWithoutStdin(), TestExecArgvUnknownPlatform(), TestInstallScriptArgv(), TestInstallScriptPassesScriptOnStdinNotArgv() (+5 more)

### Community 68 - "Image"
Cohesion: 0.18
Nodes (9): dockerConfigJSON(), TestResolveCredentials(), ResolveCredentials(), resolvePullSecret(), decodeAuths(), TestDockerConfigJSON(), TestDockerConfigJSONEscapesAwkwardValues(), TestResolvePullSecret() (+1 more)

### Community 69 - "time.Time"
Cohesion: 0.09
Nodes (27): ApplyStats(), connectorIndex(), digestFrom(), engineComponents(), exitCode(), healthStatus(), instanceFromInspect(), instanceFromPod() (+19 more)

### Community 70 - "statusreport/render.go"
Cohesion: 0.14
Nodes (20): DockerStorePlaceholders(), TestDockerStorePlaceholders(), groupOf(), JSON(), namespaceScope(), noteLine(), Render(), renderApplication() (+12 more)

### Community 71 - "statusreport/render_test.go"
Cohesion: 0.24
Nodes (15): assertNoticeAtTop(), TestSupportNoticeInGeneratedDocs(), render(), sample(), TestJSONEmptyRunIsAnEmptyList(), TestJSONIsTheSameModelTheTablesRender(), TestRenderApplicationViewBasicAndDetails(), TestRenderContainerViewAllNamespacesLeadsWithNamespace() (+7 more)

### Community 72 - "Env"
Cohesion: 0.24
Nodes (10): removeTarget(), PodmanServiceName(), workflowsFromRaw(), JavaOptions, Instance, Env, ExtraHost, rawEnv (+2 more)

### Community 73 - "solmq-conn-util configuration reference"
Cohesion: 0.10
Nodes (21): 10.1 Declaring a credential, 10.2 Mount names, 10.3 How each platform delivers them, 10.4 Registry credentials, 10. Secrets, 1. env.yaml layout, 2. Workflow discovery, 3. Variable expansion (+13 more)

### Community 74 - "scan_test.go"
Cohesion: 0.18
Nodes (23): isYAML(), matchStar(), sameFile(), Scan(), bases(), TestIsYAML(), TestMatchStar(), TestScanEmptyPatternDefaultsToStar() (+15 more)

### Community 75 - "podmanDeploy"
Cohesion: 0.09
Nodes (35): hostChecks(), podmanDeploy(), podmanRemove(), previousStoreSecrets(), podmanHostChecks(), podmanLiveChecks(), podmanResourceProblems(), TestPodmanResourceProblems() (+27 more)

### Community 76 - "Writer"
Cohesion: 0.33
Nodes (3): TestWriterLineIndent(), TestWriterRawPassthrough(), Writer

### Community 77 - "support_test.go"
Cohesion: 0.39
Nodes (8): TestAbbreviationDocInSync(), normLF(), TestCommandsDocInSync(), TestCompletionGoldenInSync(), supportNoticePlain(), TestSupportNoticeInGeneratorPage(), TestSupportNoticeInHandWrittenDocs(), Testing

### Community 78 - "libs/image.go"
Cohesion: 0.25
Nodes (8): imageSatisfies(), TestImageSatisfies(), TestValidateImageVersionQualifiers(), trimJarClassifier(), validateImageVersion(), versionComponent(), imageLibs, loadedImageLibs

### Community 79 - "Model"
Cohesion: 0.15
Nodes (18): Binding, WorkflowEnable, built, binderNames(), binderOf(), eqStrs(), TestBinderDedupAcrossWorkflows(), TestConnRefDedupCollapsesToOneBinder() (+10 more)

### Community 80 - "runner_test.go"
Cohesion: 0.06
Nodes (58): canIDenied(), Preflight(), ScriptInstalled(), attachFiles(), contains(), helperProcessArgv(), readFile(), TestDockerImageCommand() (+50 more)

### Community 81 - "createdStoreDockerSpec"
Cohesion: 0.38
Nodes (7): createdStoreDockerSpec(), envValue(), imageStartReply(), TestDeployDockerCarriesCreatedStores(), TestDeployDockerPullsAnImageItCannotInspect(), TestDeployDockerRefusesAnImageStartingOtherwise(), TestRemoveDockerNeedsNoCreatedStoreSources()

### Community 82 - ".step"
Cohesion: 0.14
Nodes (10): newProgress(), progressElapsed(), progressTrim(), actStatus(), watchStatus(), View, progress, progressMode (+2 more)

### Community 83 - "maven.go"
Cohesion: 0.11
Nodes (32): acceptDependency(), compareVersions(), compareVersionSegment(), coordKey(), extractProperties(), fetchPOM(), groupPath(), highestStable() (+24 more)

### Community 85 - "jks.go"
Cohesion: 0.18
Nodes (6): jksCert(), joinAliases(), sniff(), TestSniff(), format, jksKey

### Community 86 - "solmq-conn-util operations reference"
Cohesion: 0.15
Nodes (13): 10. download jar, 11. What gets generated, 12. Shell completion, 1. Commands, 2. validate, 3. generate, 4. deploy, 5. remove (+5 more)

### Community 87 - "libs.go"
Cohesion: 0.11
Nodes (25): defaultClient(), downloadOne(), downloadWithVerification(), fetchSHA1Sidecar(), Input, Report, isRedirectStatus(), parseSHA1Sidecar() (+17 more)

### Community 88 - "TestSelectsStores"
Cohesion: 0.67
Nodes (4): kubeNoSecrets(), TestCredentialsNotWiredIsAnError(), TestCredentialsWiredNoError(), vSolacePlainTCP()

### Community 89 - ".name"
Cohesion: 0.31
Nodes (7): builtinList(), listRanges(), omitListProvenance(), TestBuiltinList(), TestBuiltinListPicksTheNearestLine(), TestEmbeddedListRange(), embeddedList

### Community 90 - "solaceSide"
Cohesion: 0.20
Nodes (20): propsNode(), TestApplyStatusAccessAppendsAfterExistingUsers(), TestApplyStatusAccessNoOperatorUsers(), TestBuildCarriesEachWorkflowsTransformBlocks(), binderOfKind(), extraWF(), TestBuildCarriesExtraKeysOntoBothBinders(), TestBuildDropsExtraKeysTheToolManages() (+12 more)

### Community 91 - "GenerateDocker"
Cohesion: 0.14
Nodes (20): Mount, 7. Container posture, mount, Request, Resolver, TestParseExpandsNonCredentialAndWarnsOnUnsetDefaultless(), TestTargetMounts(), GenerateDocker() (+12 more)

### Community 92 - "SolaceProps"
Cohesion: 0.15
Nodes (17): Store, StoreSecret, TestStoreSecretNilSafe(), SolaceProps(), defaults(), existing(), TestSolacePropsAlwaysWritePKCS12(), TestSolacePropsSkipsSecretRefWhenNothingSelected() (+9 more)

### Community 93 - "env.yaml"
Cohesion: 0.11
Nodes (17): image, name, tag, com.solace.connector, root, logging, level, management (+9 more)

### Community 94 - "Expand"
Cohesion: 0.16
Nodes (20): Expand(), expandMap(), expandString(), expandValue(), lookupOf(), TestExpandBareDollarVarUntouched(), TestExpandBracedVar(), TestExpandCredentialFieldLeftAlone() (+12 more)

### Community 95 - "FormatScalar"
Cohesion: 0.22
Nodes (7): TestMergeProp(), TestNodeToProps(), TestMergePropNestedValues(), TestSameNode(), mergeProp(), nodeToProps(), sameNode()

### Community 96 - "solmq-conn-util design notes"
Cohesion: 0.18
Nodes (11): 10. Status, logs and cli, 11. download jar, 1. Architecture, 2. CLI, 4. Kubernetes, 5. Docker, 6. Podman, 8. TLS (+3 more)

### Community 98 - "dispatch"
Cohesion: 0.07
Nodes (65): dispatch(), captureStderr(), TestCliEngineArgvShape(), TestCliIndexSelectsFromTheSortedList(), TestCliKubernetesArgvShape(), TestCliNeedsAnAttachingRunner(), TestCliOneShotAttachesStdinWhenSomethingIsPiped(), TestCliOneShotRunsTheCommandWithNoTerminal() (+57 more)

### Community 100 - "TestDownloadSetMapMatchesModel"
Cohesion: 0.60
Nodes (6): assertSameNameSet(), keySet(), nameSet(), TestDispatchHandlersMatchModel(), TestDownloadSetMapMatchesModel(), TestPlatformMapsCoverThreeNames()

### Community 101 - "SafeToken"
Cohesion: 0.12
Nodes (15): 3. Deploy execution, CheckDeployCommand(), checkImage(), checkSecurityUserRoles(), TestCheckDeployCommandAcceptReject(), TestCheckDeployCommandEndOfFlagsMarkerMidCommand(), TestCheckDeployCommandErrorTexts(), TestSafeActuatorUser() (+7 more)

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
Cohesion: 0.09
Nodes (24): fileOwner(), fileOwner(), dockerHostChecks(), missingStoreFiles(), mountChecks(), podmanReader(), rootlessIDs(), sharedIDs() (+16 more)

### Community 106 - ".add"
Cohesion: 0.33
Nodes (12): YAMLKind(), checkContentType(), checkMisplacedTransform(), checkPayloadBlock(), checkTransform(), checkTransformExpressions(), checkTransformHeaders(), checkTransformItem() (+4 more)

### Community 107 - "Getting started with solmq-conn-util"
Cohesion: 0.25
Nodes (8): 1. Install, 2. Write a spec, 3. Validate and preview, 4. Add a platform section, 5. Deploy, 6. Check, read logs, tear down, Getting started with solmq-conn-util, Where next

### Community 108 - "yw"
Cohesion: 0.25
Nodes (16): TestFormatScalarQuoting(), FormatScalar(), blockIndicator(), Node(), q(), renderBundles(), renderCloudStream(), renderConnector() (+8 more)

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

### Community 114 - "Env"
Cohesion: 0.40
Nodes (5): instanceCommand(), instanceNamespace(), loadInstanceEnv(), resolveInstanceSession(), instanceRequest

### Community 115 - "GeneratePodman"
Cohesion: 0.11
Nodes (41): File, synthTLSWorkflowFiles(), synthWorkflowFiles(), TestConfigCarriesSecurityUserRoles(), TestConfigNoSecretsLeak(), TestConfigNumbersWorkflowsInLsOrder(), TestGenerateDockerBasics(), TestGenerateDockerCarriesStatusScript() (+33 more)

### Community 116 - "buildLeaderElection"
Cohesion: 0.15
Nodes (17): leaderNameFn, secretFn, Session, applyStatusAccess(), buildBundle(), buildLeaderElection(), dropManaged(), TestBuildLeaderElection() (+9 more)

### Community 117 - "defsWithStores"
Cohesion: 0.24
Nodes (19): TestClusterOnlyStoreNeedsAHostSource(), TestRetiredStoresBlockTiers(), tlsSelectingWF(), certsOf(), defsWithStores(), leWorkflows(), mgmtSide(), TestDeployNameTooLong() (+11 more)

### Community 118 - "7. status"
Cohesion: 0.29
Nodes (7): 7.1 Container view, 7.2 Application view, 7.3 Installing the status script, 7.4 Flags, 7.5 Exit code and cost, 7.6 Instances this tool did not deploy, 7. status

### Community 119 - "image"
Cohesion: 0.18
Nodes (11): env, DOCKERFILE, NO_COLOR, PLATFORMS, env, if, needs, outputs (+3 more)

### Community 120 - "Docker"
Cohesion: 0.24
Nodes (10): TestDockerRejectsUnsafeCommand(), TestDockerUnknownAction(), TestDockerUpAndDown(), applyDockerDefaults(), Docker, ImagePullSecret, LibsMount, Secrets (+2 more)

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
Cohesion: 0.09
Nodes (22): fixedLeaderNames(), TLSConfig, TestLeaderElectionEffectiveMode(), TestTLSConfigStoreLookup(), TestResolveCarriesTheConnectionsExtraKeys(), Side, TestConnRefSideMayTuneBinding(), TestResolveConnRef() (+14 more)

### Community 130 - "leader-election"
Cohesion: 0.22
Nodes (9): back-off-initial-interval, back-off-max-interval, back-off-multiplier, max-attempts, leader-election, conn-ref, fail-over, mode (+1 more)

### Community 131 - "checkValidatePosture"
Cohesion: 0.44
Nodes (8): checkSessionPosture(), checkValidateConflicts(), checkValidatePosture(), isTCPSHost(), stated(), statedOff(), statedText(), validateLiteral()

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

### Community 136 - "WriteFile"
Cohesion: 0.33
Nodes (5): TestWriteFileCreatesDirsAndMode(), TestWriteFileDoesNotTightenExistingFileMode(), TestWriteFileParentIsFileReturnsError(), TestWriteFileTargetIsDirectoryReturnsError(), WriteFile()

### Community 137 - "docker"
Cohesion: 0.33
Nodes (6): docker, command, name, ports, project-name, restart

### Community 138 - "Input"
Cohesion: 0.33
Nodes (6): podmanSecretRefs(), toPodmanMount(), FileSecret, Input, Mount, SecretRef

### Community 139 - "podman"
Cohesion: 0.40
Nodes (5): podman, command, name, ports, restart

### Community 140 - "XML"
Cohesion: 0.40
Nodes (5): syslogXML(), TestBothConfigsReadTheSameThreeProperties(), TestXMLDefaultsToUDP(), TestXMLPicksTheAppenderTheProtocolNames(), XML()

### Community 141 - "solmq-conn-util -- development guide"
Cohesion: 0.50
Nodes (4): Build, Release checklist, Release (CI), solmq-conn-util -- development guide

### Community 142 - "TestBuildLeaderElectionWarningsReachBuild"
Cohesion: 0.50
Nodes (4): containsSub(), TestBuildCipherConflictWarning(), TestBuildLeaderElectionWarningsReachBuild(), TestBuildMessageLoopWarning()

### Community 143 - "TestRetiredCreateNamesReportedOnlyByValidate"
Cohesion: 0.67
Nodes (3): registryImage(), retiredNamesKube(), TestRetiredCreateNamesReportedOnlyByValidate()

## Knowledge Gaps
- **11 isolated node(s):** `github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn`, `NO_COLOR`, `internal/consolidate`, `internal/deploy`, `internal/gen` (+6 more)
  These have ≤1 connection - possible missing edges or undocumented components. (Counts symbols only; 348 node(s) total have ≤1 connection when file, concept and rationale nodes are included.)
- **20 thin communities (<3 nodes) omitted from report** — run `graphify query` to explore isolated nodes.

## Suggested Questions
_Questions this graph is uniquely positioned to answer:_

- **Why does `solmq-conn-util test catalogue` connect `solmq-conn-util test catalogue` to `Cmd`, `runner_test.go`?**
  _High betweenness centrality (0.025) - this node is a cross-community bridge._
- **Are the 152 inferred relationships involving `dispatch()` (e.g. with `TestLifecycleVerbsActInPlace()` and `TestLifecycleVerbsRefuseBeforeActing()`) actually correct?**
  _`dispatch()` has 152 INFERRED edges - model-reasoned connections that need verification._
- **What connects `github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn`, `NO_COLOR`, `internal/consolidate` to the rest of the system?**
  _11 weakly-connected nodes found - possible documentation gaps or missing edges._
- **Should `main.go` be split into smaller, more focused modules?**
  _Cohesion score 0.11182795698924732 - nodes in this community are weakly interconnected._
- **Why does `solmq-conn-util operations reference` connect `solmq-conn-util operations reference` to `getting-started.md`, `7. status`?**
  _High betweenness centrality (0.023) - this node is a cross-community bridge._
- **Are the 82 inferred relationships involving `hasErr()` (e.g. with `TestCheckContainerCommandUnlistedBinaryRejected()` and `TestCheckKubeCommandDefaultKubectlUnvalidated()`) actually correct?**
  _`hasErr()` has 82 INFERRED edges - model-reasoned connections that need verification._
- **Should `validate_extra_test.go` be split into smaller, more focused modules?**
  _Cohesion score 0.09380071405387862 - nodes in this community are weakly interconnected._