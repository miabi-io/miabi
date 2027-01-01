// Copyright (c) 2026 Jonas Kaninda.
//
// This file is part of Miabi.
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"fmt"
	"time"

	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/config"
	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/enterprise"
	"github.com/miabi-io/miabi/internal/leader"
	"github.com/miabi-io/miabi/internal/netguard"
	"github.com/miabi-io/miabi/internal/nodes"
	"github.com/miabi-io/miabi/internal/proxy"
	"github.com/miabi-io/miabi/internal/services/alerting"
	"github.com/miabi-io/miabi/internal/services/analytics"
	"github.com/miabi-io/miabi/internal/services/application"
	"github.com/miabi-io/miabi/internal/services/backup"
	"github.com/miabi-io/miabi/internal/services/backupsettings"
	"github.com/miabi-io/miabi/internal/services/cluster"
	configsvc "github.com/miabi-io/miabi/internal/services/config"
	"github.com/miabi-io/miabi/internal/services/crypto"
	"github.com/miabi-io/miabi/internal/services/database"
	"github.com/miabi-io/miabi/internal/services/dbupgrade"
	"github.com/miabi-io/miabi/internal/services/eventbus"
	"github.com/miabi-io/miabi/internal/services/events"
	"github.com/miabi-io/miabi/internal/services/gitrepo"
	"github.com/miabi-io/miabi/internal/services/gpu"
	"github.com/miabi-io/miabi/internal/services/image"
	"github.com/miabi-io/miabi/internal/services/job"
	"github.com/miabi-io/miabi/internal/services/keyring"
	"github.com/miabi-io/miabi/internal/services/node"
	"github.com/miabi-io/miabi/internal/services/notify"
	"github.com/miabi-io/miabi/internal/services/placement"
	"github.com/miabi-io/miabi/internal/services/platformbackup"
	"github.com/miabi-io/miabi/internal/services/platformimage"
	"github.com/miabi-io/miabi/internal/services/proxyguard"
	"github.com/miabi-io/miabi/internal/services/quota"
	"github.com/miabi-io/miabi/internal/services/registryserver"
	"github.com/miabi-io/miabi/internal/services/route"
	"github.com/miabi-io/miabi/internal/services/secret"
	"github.com/miabi-io/miabi/internal/services/settings"
	"github.com/miabi-io/miabi/internal/services/volumebackup"
	"github.com/miabi-io/miabi/internal/storage/blob"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"github.com/miabi-io/miabi/internal/worker"
)

// runWorker starts the standalone worker; it persists deploy logs but publishes no live SSE events.
func runWorker() error {
	cfg := config.New()
	_ = cfg.InitWorker()
	cfg.InitStorage()
	crypto.Init(cfg.EncryptionKey)
	netguard.Configure(cfg.WebhookAllowPrivateTargets)
	blob.ConfigureGuard(cfg.BackupAllowPrivateTargets)
	gitrepo.ConfigureTransports(cfg.GitAllowPrivateTargets)

	db := cfg.Database.DB
	crypto.SetKeyring(keyring.NewService(repositories.NewWorkspaceKeyRepository(db)))
	defer func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	}()

	dockerClient, err := docker.New()
	if err != nil {
		logger.Fatal("failed to create docker client", "error", err)
	}
	defer func() { _ = dockerClient.Close() }()
	cfg.ProxyNetwork = node.ResolveAppNetwork(context.Background(), dockerClient, cfg.ProxyNetwork)
	node.SetAppNetwork(cfg.ProxyNetwork)
	node.SetAppNetworkAddressing(cfg.ProxySubnet, cfg.NetworkIPv6, cfg.NetworkIPv6ULAPrefix)
	node.AdoptAppNetworkAddressing(context.Background(), dockerClient)

	var proxyMgr proxy.Manager = proxy.NewMemory()
	if cfg.GomaProviderDir != "" {
		proxyMgr = proxy.NewGoma(cfg.GomaProviderDir)
	}
	producer := worker.NewProducer(cfg.Redis.Addr, cfg.Redis.Password, cfg.Redis.DB, cfg.WorkerMaxRetries)
	defer func() { _ = producer.Close() }()

	// With the filesystem backend this must be the control plane's MIABI_LOG_DIR (shared mount) or logs stay invisible.
	logStore := cfg.BuildLogStore()

	// Agent tunnels live in the server process: tasks on remote nodes fail here, use the embedded worker for multi-node.
	var localID uint
	if local, err := repositories.NewServerRepository(db).FindLocal(); err == nil {
		localID = local.ID
	}
	producer.SetLocalID(localID)
	nodeClients := nodes.NewClients(localID, dockerClient)

	// Lets worker-side services honor admin image overrides instead of the built-in Docker Hub defaults.
	imageResolver := platformimage.New(settings.NewProvider(repositories.NewSettingRepository(db), nil), map[string]string{
		platformimage.KeyGoma:  cfg.NodeGatewayImage,
		platformimage.KeyRelay: cfg.ForwardRelayImage,
	})

	appRepo := repositories.NewApplicationRepository(db)
	eventRepo := repositories.NewAppEventRepository(db)
	dbRepo := repositories.NewDatabaseRepository(db)
	eventsSvc := events.NewService(eventRepo, eventbus.New())
	eventsSvc.SetAppGone(appGone(db))
	// Record events fan out to workspace webhooks and channels via background tasks.
	eventsSvc.SetNotifier(notify.NewDispatcher(producer))
	webhookRepo := repositories.NewWebhookRepository(db)
	webhookDeliveryRepo := repositories.NewWebhookDeliveryRepository(db)
	channelRepo := repositories.NewNotificationChannelRepository(db)
	fanoutHandler := worker.NewFanoutHandler(webhookRepo, channelRepo, eventRepo, producer, cfg.Redis.Client)
	webhookHandler := worker.NewWebhookDeliverHandler(webhookRepo, webhookDeliveryRepo, eventRepo, appRepo, dbRepo)
	channelHandler := worker.NewChannelSendHandler(channelRepo, eventRepo, appRepo, dbRepo, notify.NewRegistry())
	secretService := secret.NewService(repositories.NewSecretRepository(db))
	// Must apply the same domain-verification gate as the API server, or a deploy re-renders unverified routes live.
	workerRouteSvc := route.NewService(repositories.NewRouteRepository(db), repositories.NewMiddlewareRepository(db), appRepo, repositories.NewReleaseRepository(db), repositories.NewServerRepository(db), proxyMgr)
	workerRouteSvc.SetReplicas(repositories.NewAppReplicaRepository(db))
	workerRouteSvc.SetDomains(repositories.NewDomainRepository(db))
	workerRouteSvc.SetWorkspacePolicy(repositories.NewWorkspaceRepository(db))
	deployHandler := worker.NewDeployHandler(
		appRepo,
		repositories.NewDeploymentRepository(db),
		repositories.NewReleaseRepository(db),
		repositories.NewRegistryRepository(db),
		repositories.NewGitRepoRepository(db),
		repositories.NewPortBindingRepository(db),
		repositories.NewVolumeRepository(db),
		repositories.NewStackEnvVarRepository(db),
		repositories.NewRouteRepository(db),
		nodeClients,
		eventbus.New(),
		workerRouteSvc,
		eventsSvc,
		producer,
		secretService,
	)
	deployHandler.SetLogStore(logStore)
	deployHandler.SetManagedEnv(managedEnvSource(db))
	// Serialize concurrent deploys of the same app across workers.
	deployHandler.SetDeployLock(worker.NewRedisDeployLock(cfg.Redis.Client))

	dbService := database.NewService(repositories.NewDatabaseRepository(db), nodeClients, producer)
	dbService.SetImageResolver(imageResolver) // honor admin image overrides on worker-side provisioning
	// Provisioning and upgrades run here, so this is the instance that records their outcomes.
	dbService.SetEventRecorder(eventsSvc)
	provisionHandler := worker.NewProvisionDBHandler(dbService)

	upgradeAppService := application.NewService(
		appRepo,
		repositories.NewDeploymentRepository(db),
		repositories.NewReleaseRepository(db),
		repositories.NewVolumeRepository(db),
		repositories.NewRouteRepository(db),
		repositories.NewNetworkRepository(db),
		repositories.NewStackRepository(db),
		repositories.NewAppPortRepository(db),
		eventRepo,
		nodeClients,
		producer,
		eventsSvc,
	)
	upgradeAppService.SetPortBindings(repositories.NewPortBindingRepository(db))
	upgradeAppService.SetStackEnv(repositories.NewStackEnvVarRepository(db))
	workerRouteSvc.SetAddressListener(upgradeAppService.MarkAddressConsumers)
	upgradeBackupService := backup.NewService(repositories.NewBackupRepository(db), repositories.NewDatabaseRepository(db), nodeClients)
	upgradeBackupService.SetDDLRunner(dbService)
	upgradeBackupService.SetImageResolver(imageResolver)
	upgradeBackupService.SetLogStore(logStore)
	upgradeBackupService.SetEventRecorder(eventsSvc)
	dbService.SetAppController(dbupgrade.AppController(upgradeAppService))
	dbService.SetLogicalBackup(dbupgrade.Backup(upgradeBackupService))
	upgradeHandler := worker.NewUpgradeDBHandler(dbService)

	jobHandler := worker.NewJobHandler(
		repositories.NewJobRepository(db),
		appRepo,
		repositories.NewStackEnvVarRepository(db),
		repositories.NewRouteRepository(db),
		repositories.NewRegistryRepository(db),
		nodeClients,
		secretService,
	)
	jobHandler.SetLogStore(logStore)
	jobHandler.SetManagedEnv(managedEnvSource(db))

	securityQuota := quota.NewService(
		repositories.NewPlanRepository(db),
		repositories.NewWorkspaceQuotaRepository(db),
		appRepo,
		repositories.NewVolumeRepository(db),
		repositories.NewDatabaseRepository(db),
		cfg.PlanEnforcement,
	)
	// Declared Jobs: a run waits for its app's deploy, and onRelease Jobs run when a release activates.
	jobHandler.SetDeployWait(repositories.NewDeploymentRepository(db), repositories.NewReleaseRepository(db))
	releaseJobs := job.NewService(repositories.NewJobRepository(db), appRepo, repositories.NewReleaseRepository(db), nodeClients, producer, 3600)
	releaseJobs.SetQuota(securityQuota)
	releaseJobs.SetDeployments(repositories.NewDeploymentRepository(db))
	releaseJobs.SetVolumes(repositories.NewVolumeRepository(db), job.NodeNames(repositories.NewServerRepository(db)))
	deployHandler.SetReleaseHook(releaseJobs.ReleaseActivated)
	deployHandler.SetPreRelease(jobHandler, releaseJobs)
	deployHandler.SetDatabases(repositories.NewDatabaseRepository(db))
	jobHandler.SetFailureHook(releaseJobs.RunFailed)
	// Restricted profile is Enterprise-only; the same edition governs analytics retention below.
	edition := enterprise.New(db, enterprise.LicenseSource{File: cfg.LicenseFile, Token: cfg.License}, cfg.DeploymentURL(), installIDOf(db))
	securityQuota.SetEdition(edition)
	securityQuota.SetForceNonRoot(cfg.ForceNonRootUser)
	securityQuota.SetCPUOvercommit(cfg.QuotaCPUOvercommit)
	securityResolver := newSecurityResolver(cfg, securityQuota)
	grantGuard := newGrantGuard(cfg.ContainerGrantsEnabled, repositories.NewWorkspaceRepository(db), securityQuota)
	deployHandler.SetSecurity(securityResolver, cfg.SecurityInitImage)
	deployHandler.SetGrantGuard(grantGuard)
	routedGuard := proxyguard.NewPolicy(repositories.NewServerRepository(db), repositories.NewWorkspaceRepository(db))
	deployHandler.SetRoutedGuard(routedGuard)
	deployHandler.SetHostMountGuard(newHostMountGuard(repositories.NewWorkspaceRepository(db)))
	configService := configsvc.NewService(repositories.NewConfigRepository(db))
	deployHandler.SetConfigs(configService)
	deployHandler.SetBuilderPolicy(securityQuota)
	poolPlacement := placement.NewService(repositories.NewClusterRepository(db), repositories.NewServerRepository(db), nil)
	poolPlacement.SetPolicy(securityQuota)
	deployHandler.SetPoolPolicy(poolPlacement)
	if cfg.AnalyticsEnabled {
		deployHandler.SetCanaryGuard(analytics.NewCanaryGuard(repositories.NewAnalyticsRepository(db)))
	}
	deployHandler.SetStorageClasses(repositories.NewStorageClassRepository(db))
	gpuScheduler := gpu.NewService(
		repositories.NewGPUDeviceRepository(db),
		repositories.NewServerRepository(db),
		appRepo,
		nodeClients,
		gpu.Config{Enabled: cfg.GPUEnabled, NvidiaRuntime: cfg.NvidiaRuntime, ProbeImage: cfg.GPUProbeImage},
	)
	gpuScheduler.SetQuota(securityQuota)
	deployHandler.SetGPU(gpuScheduler)
	jobHandler.SetGPU(gpuScheduler)
	jobHandler.SetSecurity(securityResolver, cfg.SecurityInitImage)
	jobHandler.SetGrantGuard(grantGuard)
	jobHandler.SetRoutedGuard(routedGuard)

	subnetAllocator := newSubnetAllocator(cfg, db)
	deployHandler.SetAllocator(subnetAllocator)
	deployHandler.SetClusterConcurrency(cfg.WorkerConcurrency / 2)
	jobHandler.SetAllocator(subnetAllocator)
	dbService.SetAllocator(subnetAllocator)
	upgradeBackupService.SetAllocator(subnetAllocator)

	clusterService := cluster.NewService(nodeClients, node.NewService(repositories.NewServerRepository(db), dockerClient))
	clusterService.SetStore(repositories.NewClusterRepository(db))
	// The worker holds no agent tunnels, so it leaves writing swarm state to the control plane.
	clusterService.SetLeader(leader.Never)
	nodeClients.SetSwarmManagers(clusterService.Manager)
	clusterService.SetAllocator(subnetAllocator)
	dbService.SetSwarmNetworks(clusterService)
	clusterService.Refresh(context.Background())
	go clusterService.RefreshLoop(context.Background(), 30*time.Second)
	deployHandler.SetCluster(clusterService)
	jobHandler.SetCluster(clusterService)
	workerRouteSvc.SetCluster(clusterService)
	wireDeployCertificates(workerRouteSvc, clusterService, db)

	deployHandler.SetBuildProvenance(
		imageResolver,
		image.NewService(repositories.NewImageRepository(db), repositories.NewReleaseRepository(db)),
	)

	registryDistributor := registryserver.NewService(
		repositories.NewRegistrySettingsRepository(db), imageResolver,
		clusterService,
		nil, repositories.NewWorkspaceRepository(db), nil, cfg.ProxyNetwork, cfg.ControlURL, cfg.Registry,
	)

	registryDistributor.SetInternalNetwork(cfg.InternalNetwork)
	registryDistributor.SetEntitlements(edition)
	deployHandler.SetDistributor(registryDistributor)
	jobHandler.SetDistributor(registryDistributor)
	deployHandler.SetNodeNamer(func(swarmNodeID string) string {
		if srv, err := repositories.NewServerRepository(db).FindBySwarmNodeID(swarmNodeID); err == nil {
			return srv.Name
		}
		return ""
	})
	wireDeployPortPolicy(deployHandler, db, edition, cfg)

	volumeBackupSvc := volumebackup.NewService(repositories.NewVolumeBackupRepository(db), repositories.NewVolumeRepository(db), nodeClients, cfg.ProxyNetwork)
	volumeBackupSvc.SetImageResolver(imageResolver) // honor admin override for the volume-bkup image
	volumeBackupSvc.SetS3Provider(backupsettings.NewService(repositories.NewWorkspaceBackupSettingsRepository(db)))
	volumeBackupSvc.SetLogStore(logStore)
	volumeBackupSvc.SetInternalNetwork(cfg.InternalNetwork)
	// The worker's bus is local, so the bell picks the notice up on its next refresh rather than live.
	volumeBackupSvc.SetReporter(alerting.NewBackupReporter(alerting.NewWorkspaceNotifier(
		repositories.NewWorkspaceRepository(db), repositories.NewNotificationInboxRepository(db), nil)))
	volumeBackupHandler := worker.NewVolumeBackupHandler(volumeBackupSvc)

	pbHost, pbPort, pbName, pbUser, pbPass, pbSSL := cfg.Database.PostgresConn()
	platformBackupSvc := platformbackup.NewService(
		repositories.NewPlatformBackupRepository(db),
		repositories.NewPlatformBackupSetRepository(db),
		repositories.NewPlatformBackupSettingsRepository(db),
		nodeClients,
		platformbackup.DBConn{Host: pbHost, Port: pbPort, Name: pbName, User: pbUser, Password: pbPass, SSLMode: pbSSL},
		cfg.ProxyNetwork,
	)
	platformBackupSvc.SetInternalNetwork(cfg.InternalNetwork)
	platformBackupSvc.SetImageResolver(imageResolver)
	platformBackupSvc.SetLogStore(logStore)
	platformBackupSvc.SetEnv(cfg.PlatformBackup)
	platformBackupSvc.EnableTenantCapture(db, upgradeBackupService)
	platformBackupHandler := worker.NewPlatformBackupHandler(platformBackupSvc)

	pipelineHandler := worker.NewPipelineHandler(
		repositories.NewPipelineRepository(db),
		appRepo,
		repositories.NewDeploymentRepository(db),
		repositories.NewGitRepoRepository(db),
		image.NewService(repositories.NewImageRepository(db), repositories.NewReleaseRepository(db)),
		nodeClients,
		eventbus.New(),
		producer,
	)
	pipelineHandler.SetLogStore(logStore)
	pipelineHandler.SetSecrets(secretService)
	pipelineHandler.SetVersions(newVersionService(db, registryDistributor))

	srv := worker.NewServer(cfg.Redis.Addr, cfg.Redis.Password, cfg.Redis.DB, cfg.WorkerConcurrency, false)

	// Shares the embedded worker's consumer group, so events are rolled up exactly once.
	if cfg.AnalyticsEnabled {
		analyticsConsumer := worker.NewAnalyticsConsumer(
			cfg.Redis.Client,
			repositories.NewRouteRepository(db),
			repositories.NewAnalyticsRepository(db),
			cfg.AnalyticsStream, analyticsConsumerName("worker"),
			time.Duration(cfg.AnalyticsFlushSeconds)*time.Second, analyticsRetention(cfg, edition),
			analytics.NewLiveTracker(cfg.Redis.Client, liveWindow(cfg)),
		)

		stopAnalytics := analyticsConsumer.Start(context.Background())
		defer stopAnalytics()
	}

	if cfg.WorkerHealthEnabled {
		healthAddr := fmt.Sprintf(":%d", cfg.Port)
		stopHealth := worker.NewHealthServer(healthAddr, db, cfg.Redis.Client).Start()
		defer stopHealth()
		logger.Info("worker health endpoints", "addr", healthAddr)
	}

	logger.Info("Miabi worker started", "version", config.Version, "concurrency", cfg.WorkerConcurrency)

	return srv.Run(worker.NewMux(deployHandler, provisionHandler, upgradeHandler, fanoutHandler, webhookHandler, channelHandler, jobHandler, volumeBackupHandler, pipelineHandler, platformBackupHandler, nil, nil))
}
