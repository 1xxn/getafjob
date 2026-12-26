package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/go-rod/rod/lib/proto"
	"github.com/google/uuid"
	"github.com/riverqueue/river"

	"github.com/1xxn/getafjob/internal/answers"
	answersstore "github.com/1xxn/getafjob/internal/answers/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/application"
	applicationstore "github.com/1xxn/getafjob/internal/application/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/discovery"
	discoverystore "github.com/1xxn/getafjob/internal/discovery/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/discovery/adapters/sources"
	"github.com/1xxn/getafjob/internal/discovery/urlimport"
	"github.com/1xxn/getafjob/internal/gateway"
	"github.com/1xxn/getafjob/internal/gen/proto/runner/v1/runnerv1connect"
	"github.com/1xxn/getafjob/internal/identity"
	identitystore "github.com/1xxn/getafjob/internal/identity/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/matching"
	matchingstore "github.com/1xxn/getafjob/internal/matching/adapters/pgstore"
	notifystore "github.com/1xxn/getafjob/internal/notify/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/platform/blob"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/crypto"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/events"
	"github.com/1xxn/getafjob/internal/platform/httpx"
	"github.com/1xxn/getafjob/internal/platform/maintenance"
	"github.com/1xxn/getafjob/internal/platform/netguard"
	"github.com/1xxn/getafjob/internal/platform/presence"
	"github.com/1xxn/getafjob/internal/platform/queue"
	"github.com/1xxn/getafjob/internal/platform/webpush"
	"github.com/1xxn/getafjob/internal/portals"
	portalscrypto "github.com/1xxn/getafjob/internal/portals/adapters/crypto"
	portalsstore "github.com/1xxn/getafjob/internal/portals/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/preview"
	previewstore "github.com/1xxn/getafjob/internal/preview/pgstore"
	"github.com/1xxn/getafjob/internal/privacy"
	"github.com/1xxn/getafjob/internal/profile"
	profilestore "github.com/1xxn/getafjob/internal/profile/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/profile/cvimport"
	"github.com/1xxn/getafjob/internal/runner/agent"
	"github.com/1xxn/getafjob/internal/runner/ats"
	"github.com/1xxn/getafjob/internal/runner/browser"
	"github.com/1xxn/getafjob/internal/runner/reader"
	"github.com/1xxn/getafjob/internal/support"
	"github.com/1xxn/getafjob/internal/tracking"
	trackingimap "github.com/1xxn/getafjob/internal/tracking/adapters/imap"
	"github.com/1xxn/getafjob/internal/web"
	"github.com/1xxn/getafjob/internal/web/apiv1"
	"github.com/1xxn/getafjob/internal/web/views"
	"github.com/1xxn/getafjob/internal/wishes"
	wishesstore "github.com/1xxn/getafjob/internal/wishes/adapters/pgstore"
)

// maxBody caps request bodies of the web role (uploads get their own, larger limits later).
const maxBody = 1 << 20

// serve: web UI, API v1, SSE and runner gateway.
func serve(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	pool, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabasePassword, "getafjob-serve")
	if err != nil {
		return err
	}
	defer pool.Close()

	health := httpx.NewHealth(logger)
	health.Add("database", db.Ping(pool))
	health.Add("schema", db.SchemaCurrent(pool))
	var apps *application.Service // set below; the settings are needed before
	ops := newOperator(cfg, pool, func() *application.Service { return apps })
	mailer, err := newMailer(cfg, ops)
	if err != nil {
		return err
	}
	go flushCounts(ctx, ops, logger)
	mux := http.NewServeMux()
	health.Register(mux)
	ring, err := crypto.NewKeyring(cfg.MasterKey, cfg.MasterKeyOld)
	if err != nil {
		return fmt.Errorf("GETAFJOB_MASTER_KEY: %w", err)
	}
	env := crypto.NewEnvelope(ring, pool)
	people, err := newIdentityStore(ctx, pool, env)
	if err != nil {
		return err
	}
	ids := identity.NewService(people, mailer, cfg.PublicURL).WithZone(cfg.TimeZone)
	if err := ids.EnablePasskeys(cfg.PublicURL); err != nil {
		return err
	}
	if cfg.BlobURL == "" {
		return errors.New("GETAFJOB_BLOB_URL is not set")
	}
	files, err := blob.Open(cfg.BlobURL, blob.S3Credentials{AccessKey: cfg.BlobAccessKey, SecretKey: cfg.BlobSecretKey})
	if err != nil {
		return err
	}
	pstore := profilestore.New(pool)
	inserter, err := queue.NewInserter(pool, logger)
	if err != nil {
		return err
	}
	next := planNext{ins: inserter, logger: logger}
	profiles := profile.NewService(pstore, env).WithOnChange(func(ctx context.Context, userID uuid.UUID) {
		if _, err := inserter.Insert(context.WithoutCancel(ctx), MatchArgs{UserID: userID}, nil); err != nil {
			logger.WarnContext(ctx, "matching not queued", "err", err)
		}
		next.Answered(ctx, userID)
	}).WithOnTitles(func(ctx context.Context, _ uuid.UUID, titles []string) {
		// The first titles start the first crawl, new ones a search of their own. Both follow the schedule's switch.
		if cfg.CrawlInterval > 0 {
			if _, err := inserter.Insert(context.WithoutCancel(ctx), CrawlDueArgs{}, nil); err != nil {
				logger.WarnContext(ctx, "crawl check not queued", "err", err)
			}
		}
		if cfg.WatchInterval > 0 {
			if _, err := inserter.Insert(context.WithoutCancel(ctx), WatchArgs{Titles: titles}, nil); err != nil {
				logger.WarnContext(ctx, "search for new titles not queued", "err", err)
			}
		}
	})
	sealedFiles := blob.NewSealed(files, env)
	docs := profile.NewDocuments(pstore, sealedFiles, env)
	extractor, err := cvimport.NewExtractor()
	if err != nil {
		return err
	}
	notifySvc, _, vapidPub := newNotifyService(ctx, pool, env, cfg, ops, logger)
	astore := applicationstore.New(pool).WithSealer(env)
	apps = application.NewService(astore).WithPlanLimit(allowance(ops)).WithRules(matching.RulesVersion).WithOnSettings(next.Answered).
		WithOnConsent(func(ctx context.Context, userID uuid.UUID, c application.Consent, given bool) error {
			code := "application." + string(c) + map[bool]string{true: "_given", false: "_withdrawn"}[given]
			return ids.Record(ctx, userID, code, map[string]any{"version": application.MandateVersion})
		})
	if !cfg.Pace {
		apps.WithoutGap()
	}
	items := profile.NewItems(pstore, env).WithOnChange(next.Answered)
	appNotifier := newNotifyAppNotifier(notifySvc, apps, cfg.TimeZone)
	portalsStore := portalsstore.New(pool)
	portalsCipher := portalscrypto.NewCipher(env)
	portalsSvc := portals.NewService(portalsStore, portalsCipher, newAutonomyAdapter(apps), ops.On(operator.FeatureEasyApply))
	sites := portals.NewSites(portalsStore, portalsCipher)
	maint := maintenance.New(pool)
	liveEvents := events.NewHub()
	go events.Listen(ctx, pool, liveEvents, logger)
	mailOptions := tracking.Options{Files: sealedFiles, Apps: mailMoves{apps}, People: mailPeople{ids, profiles}, Jobs: mailJobs{inserter}}
	mailOptions.Mailbox, mailOptions.MailboxOn = trackingimap.NewClient(cfg.EgressProxy), ops.On(operator.FeatureMailbox)
	trackingSvc := newTracking(pool, env, cfg, mailOptions, logger)
	emb := loadEmbedder(cfg, logger)
	data := runData{profiles: profiles, items: items, docs: docs, stations: profile.NewStations(pstore, env), jobs: astore, apps: astore, portals: portalsSvc, mails: trackingSvc, now: time.Now,
		fixture: devFixtureHost(cfg, logger)}
	data.made = newDocuments(pool, env, data)
	here := &presence.Tracker{}
	devices := application.NewDevices(apps.WithDevices(deviceRules(ops)), astore)
	var gw *gateway.Server
	var formsAhead web.Foresight // nil without a runner
	if cfg.RunnerSecret != "" {
		atsMetrics, err := ats.NewTracker()
		if err != nil {
			return err
		}
		apps.WithOriginCheck(data.VettedOrigin)
		model, err := newAnswerModel(cfg, logger)
		if err != nil {
			return err
		}
		desk := newAnswerDesk(pool, env, data, apps, emb, model)
		forms := newForesight(pool, env, desk, nil)
		appNotifier.mayAsk, formsAhead = forms.MayPush, forms
		gw = &gateway.Server{Runs: application.NewRuns(apps, astore), Apps: apps, Shots: sealedFiles,
			Secret: cfg.RunnerSecret.Reveal(), Devices: devices, DevicesOn: ops.On(operator.FeatureHomeRunner), ExtensionOn: ops.On(operator.FeatureExtension), Logger: logger, Notify: appNotifier.YourTurn, NotifyApproval: appNotifier.ApprovalAsked, ATSMetrics: atsMetrics,
			Portals: portalsSvc, Paused: maint.Held, Ended: next.Ended,
			Accounts: sites, Presence: here, NotifyCheck: appNotifier.CheckWaits, ReadsMail: trackingSvc.ReadsCodes,
			Forms: formSink{forms}, Data: data, Seen: runnerSeen(ops, logger), Answers: desk}
		go gw.ReapLost(ctx)
	}

	if gw != nil {
		go deliverCodes(ctx, trackingSvc, gw, logger)
	}
	extension := newAssistService(pool, profiles, items, docs, apps, logger)

	dstore := discoverystore.New(pool)
	mstore := matchingstore.New(pool)
	listings := matching.NewListings(mstore)
	help := newSupport(pool, env, cfg, ops, files, support.Options{Apps: supportApps{apps}, Log: supportLog{ops}, Jobs: supportJobs{inserter}, Online: here.Here}, logger)
	supportFigures(ops, help)
	ops.AddFigures(jobFigures(pool))
	looks := userLooks{profiles: profiles, apps: apps, blocked: listings, now: time.Now}
	told := wishes.NewService(wishesstore.New(pool), looks, env)
	stations := profile.NewStations(pstore, env)
	privacySvc := privacy.NewService(ids, profiles, items, docs, apps, listings, env, sealedFiles).WithStations(stations).
		WithExtras(privacy.Extras{MailLog: mailLog(ops), Notes: apps, Made: data.made, Searches: matching.NewSavedSearches(mstore, listings), Blocklist: listings,
			Notify: notifySvc, Mailbox: trackingSvc, Sites: sites, Computers: devices, Wishes: exportedWishes{told}, Support: supportExport{help}})
	crawlQueue := NewCrawlQueue(inserter, pool)
	evaluator := NewMatchEvaluator(profileCriteria{svc: profiles, store: pstore}, mstore)
	discoverySvc := urlimport.NewService(urlimport.Options{
		Client: netguard.NewClient(netguard.ClientOptions{
			Proxy:   cfg.EgressProxy,
			Timeout: 20 * time.Second,
		}),
		Discovery: dstore,
		Boards:    dstore,
		Matcher:   evaluator,
		Queue:     crawlQueue,
		Coverage:  dstore,
		Listed:    listings.Listed,
	})
	plans, err := newBilling(ctx, cfg, pool, env, inserter, ids, apps, ops, logger)
	if err != nil {
		return err
	}
	privacySvc.WithContracts(contractKeeper{plans})
	importer := cvimport.NewImporter(docs, profiles, stations, extractor)
	visitors := preview.NewService(previewstore.New(pool), importer, emb)
	go visitors.Sweep(ctx, logger)
	if gw != nil {
		public := gw.Public()
		for _, p := range gateway.PublicPaths {
			mux.Handle("POST "+p, public)
		}
	}
	apiv1.Mount(mux, extensionAccess{extension, devices}, discoverySvc, ops.On(operator.FeatureExtension))
	(&web.Server{Identity: ids, Logger: logger, Profile: profiles, Documents: docs, Items: items, Stations: stations,
		Importer: importer, Jobs: listings, Searches: matching.NewSavedSearches(mstore, listings), Discovery: discoverySvc,
		PushStore: webpush.NewStore(pool), VAPIDPublicKey: vapidPub, Apps: apps, Tracking: trackingSvc, Mail: trackingSvc, SiteAccounts: sites, Papers: data.made, Looks: looks, Wishes: told, Notify: notifySvc, ExtensionURL: cfg.ExtensionURL, Portals: portalsSvc, Privacy: privacySvc, Shots: sealedFiles, Handoffs: gw, Found: answers.NewService(answersstore.New(pool), env), Events: liveEvents, Foresight: formsAhead, Presence: here, TimeZone: cfg.TimeZone,
		System: systemFacts{pool: pool, cfg: cfg}, Ops: adminOps{pool: pool, queue: inserter}, Operator: ops, Devices: devices,
		Features:    views.Features{Billing: plans.Enabled()},
		Maintenance: newMaintenanceControl(pool, maint),
		Public:      web.Public{Facts: currentFacts(cfg, ops), Base: cfg.PublicURL, Preview: visitors, Google: newGoogle(cfg)},
		Billing:     plans, Support: help}).Register(mux) //nolint:contextcheck // templ hands the context to every part

	h := httpx.Instrument(httpx.RequestLog(httpx.Protect(maintenanceAPI(maint, httpx.Routes(mux)), maxBody, cfg.PublicURL.Scheme == "https",
		httpx.Upload{Path: "/documents", Max: web.MaxUpload}, httpx.Upload{Path: "/setup/cv", Max: web.MaxUpload},
		httpx.Upload{Path: "/help/messages", Max: support.MaxFiles*support.MaxFile + 64<<10}, httpx.Upload{Path: "/admin/messages/send", Max: support.MaxFiles*support.MaxFile + 64<<10}, httpx.Upload{Path: "/preview", Max: preview.MaxFile + 64<<10}, httpx.Upload{Path: gateway.PublicPaths[0], Max: gateway.MaxMessage}), logger))

	// UI and gateway keep answering until nothing is being sent any more, then they stop together: when one fails, the
	// other is shut down.
	if gw != nil {
		drained, cancel := afterDrain(ctx, gw, cfg.DrainTimeout, logger)
		defer cancel()
		ctx = drained
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	gatewayDone := make(chan error, 1)
	if gw == nil {
		logger.Info("runner gateway off: GETAFJOB_RUNNER_SECRET is not set")
		close(gatewayDone)
	} else {
		gmux := http.NewServeMux()
		gw.Mount(gmux)
		go func() {
			err := httpx.Run(ctx, httpx.NewServer(cfg.GatewayAddr, httpx.Instrument(gmux), logger), cfg.ShutdownTimeout, logger)
			stop()
			gatewayDone <- err
		}()
	}
	err = httpx.Run(ctx, httpx.NewServer(cfg.HTTPAddr, h, logger), cfg.ShutdownTimeout, logger)
	stop()
	return errors.Join(err, <-gatewayDone)
}

// worker: background jobs on River (crawl, identity cleanup); health on the internal address.
func worker(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	pool, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabasePassword, "getafjob-worker")
	if err != nil {
		return err
	}
	defer pool.Close()

	var apps *application.Service // set below; the settings are needed before
	ops := newOperator(cfg, pool, func() *application.Service { return apps })
	store := discoverystore.New(pool)
	workers := river.NewWorkers()
	client := sourceClient(cfg)
	metrics, err := newCrawlMetrics()
	if err != nil {
		return err
	}
	ring, err := crypto.NewKeyring(cfg.MasterKey, cfg.MasterKeyOld)
	if err != nil {
		return fmt.Errorf("GETAFJOB_MASTER_KEY: %w", err)
	}
	env := crypto.NewEnvelope(ring, pool)
	var sealed *blob.Sealed
	var files blob.Store
	if cfg.BlobURL != "" {
		if files, err = blob.Open(cfg.BlobURL, blob.S3Credentials{AccessKey: cfg.BlobAccessKey, SecretKey: cfg.BlobSecretKey}); err != nil {
			return err
		}
		sealed = blob.NewSealed(files, env)
	}
	pstore := profilestore.New(pool)
	mstore := matchingstore.New(pool)
	recheck := urlimport.NewService(urlimport.Options{Client: netguard.NewClient(netguard.ClientOptions{
		Proxy: cfg.EgressProxy, Timeout: 20 * time.Second})})
	crawled := func(ctx context.Context) (bool, error) {
		run, err := store.LatestCrawlRun(ctx)
		return run != nil, err
	}
	progress := newProgressSink(store.SaveRunProgress, client.Lanes, logger)
	go progress.run(ctx, progressEvery)
	river.AddWorker(workers, &crawlWorker{svc: discovery.NewService(store).WithImportChecker(recheck).WithProgress(progress.report), boards: store, states: store, catalog: store, client: client, portals: ops.Searched,
		terms: preferenceTerms(pstore, logger), logger: logger, timeout: 90 * time.Minute, metrics: metrics,
		notify: pageNotifier(pool, logger), latest: store.LatestJobID})
	river.AddWorker(workers, &watchWorker{svc: discovery.NewService(store).WithProgress(progress.report), boards: store, client: client,
		terms: preferenceTerms(pstore, logger), portals: ops.Searched, crawled: crawled, logger: logger})
	waiting := crawlWaiting(pool)
	river.AddWorker(workers, &boardDiscoveryWorker{
		discovery: discovery.NewBoardDiscovery(store, store, sources.NewFinder(client)), logger: logger, metrics: metrics,
		waiting: waiting})
	busy := crawlBusy(pool)
	if cfg.CrawlInterval > 0 {
		terms := preferenceTerms(pstore, logger)
		river.AddWorker(workers, &crawlDueWorker{interval: cfg.CrawlInterval, last: store.LatestCrawlStart, busy: busy,
			wanted: func(ctx context.Context) (bool, error) { t, err := terms(ctx); return len(t.Queries) > 0, err },
			now:    time.Now})
	}
	river.AddWorker(workers, &tenantsWorker{index: sources.NewCommonCrawl(client), store: store, logger: logger,
		crawled: crawled, waiting: busy})
	river.AddWorker(workers, &backlogWorker{svc: discovery.NewService(store).WithProgress(progress.report), boards: store, states: store,
		client: client, latest: store.LatestJobID, crawled: crawled, waiting: waiting, busy: busy, logger: logger})
	river.AddWorker(workers, &careerSitesWorker{logger: logger, sites: discovery.NewSiteDiscovery(store,
		sources.NewSiteFinder(client), sources.NewWebDataCommons(client), sources.NewWikidata(client)),
		crawled: crawled, waiting: busy})
	astore := applicationstore.New(pool).WithSealer(env)
	apps = application.NewService(astore).WithPlanLimit(allowance(ops)).WithRules(matching.RulesVersion)
	if cfg.Pace {
		pace := application.DefaultPace
		pace.Zone = cfg.TimeZone
		apps.WithPace(pace)
	}
	ids := identity.NewService(identitystore.New(pool), nil, cfg.PublicURL)
	docs := profile.NewDocuments(pstore, sealed, env)
	items := profile.NewItems(pstore, env)
	privacySvc := privacy.NewService(ids, profile.NewService(pstore, env), items, docs, apps, nil, env, sealed)
	river.AddWorker(workers, &cleanupWorker{privacy: privacySvc, steps: astore, ops: ops, logger: logger})
	river.AddWorker(workers, &recoverWorker{svc: apps, logger: logger})
	inserter, err := queue.NewInserter(pool, logger)
	if err != nil {
		return err
	}
	plans, err := newBilling(ctx, cfg, pool, env, inserter, ids, apps, ops, logger)
	if err != nil {
		return err
	}
	addBillingWorkers(workers, plans)
	if err := registerBusiness(pool, plans); err != nil {
		return err
	}
	notifySvc, pusher, _ := newNotifyService(ctx, pool, env, cfg, ops, logger)
	if err := addOperatorWorkers(workers, cfg, ops, notifySvc, pusher, logger); err != nil {
		return err
	}
	appNotifier := newNotifyAppNotifier(notifySvc, apps, cfg.TimeZone)
	alerts := newJobAlert{settings: apps, jobs: matching.NewListings(mstore), progress: notifystore.New(pool),
		notify: notifySvc, logger: logger}
	emb := loadEmbedder(cfg, logger)
	river.AddWorker(workers, &matchWorker{logger: logger, notify: pageNotifier(pool, logger), alert: alerts.alert,
		svc: matching.NewService(profileCriteria{svc: profile.NewService(pstore, env), store: pstore}, mstore, mstore).
			WithEmbedder(emb).WithFeedback(mstore)})
	river.AddWorker(workers, &handoffWorker{svc: apps, notifier: appNotifier, logger: logger})
	river.AddWorker(workers, &dailySummaryWorker{svc: notifySvc, logger: logger})
	river.AddWorker(workers, &searchAlertWorker{searches: matching.NewSavedSearches(mstore, matching.NewListings(mstore)),
		notify: notifySvc, logger: logger})
	river.AddWorker(workers, &emailBundleWorker{svc: notifySvc, logger: logger})
	data := runData{profiles: profile.NewService(pstore, env), items: items, docs: docs, stations: profile.NewStations(pstore, env), jobs: astore, apps: astore, now: time.Now}
	data.made = newDocuments(pool, env, data)
	desk := newAnswerDesk(pool, env, data, apps, emb, nil) // it only checks, and a check asks no model
	ahead := newForesight(pool, env, desk, client)
	apps.WithRating(either(ratingUser(pool), readingFor(pool, ahead)))
	plan := &userPlanner{svc: apps, desk: desk, forms: ahead, rating: ratingUser(pool), logger: logger}
	river.AddWorker(workers, &planWorker{userPlanner: plan})
	river.AddWorker(workers, &planRoundWorker{svc: apps, insert: insertSlots, logger: logger})
	river.AddWorker(workers, &planSlotWorker{userPlanner: plan})
	river.AddWorker(workers, &formsWorker{svc: ahead, logger: logger})
	mailQueue, err := queue.NewInserter(pool, logger)
	if err != nil {
		return err
	}
	mails := newTracking(pool, env, cfg, tracking.Options{Files: sealed, Apps: mailMoves{apps}, People: mailPeople{ids, profile.NewService(pstore, env)},
		Notifier: mailNews{appNotifier}, Jobs: mailJobs{mailQueue}, Mailbox: trackingimap.NewClient(cfg.EgressProxy)}, logger)
	river.AddWorker(workers, &inboxWorker{on: ops.On(operator.FeatureMailbox), svc: mails, logger: logger})
	river.AddWorker(workers, &mailReadWorker{svc: mails})
	river.AddWorker(workers, &mailSendWorker{svc: mails})
	river.AddWorker(workers, &mailSweepWorker{svc: mails, logger: logger})
	help := newSupport(pool, env, cfg, ops, files, support.Options{Notifier: supportNews{notifySvc}, Log: supportLog{ops}, Jobs: supportJobs{mailQueue}}, logger)
	supportFigures(ops, help)
	ops.AddFigures(jobFigures(pool))
	river.AddWorker(workers, &supportSweepWorker{svc: help})
	river.AddWorker(workers, &supportMailWorker{svc: help})
	jobs, err := queue.NewWorker(pool, queue.Options{Workers: workers, Periodic: periodicJobs(cfg), Logger: logger,
		Failed: jobFailed(ops, logger), Paused: maintenance.New(pool).On})
	if err != nil {
		return err
	}
	if err := jobs.Start(ctx); err != nil {
		return err
	}
	// An update brought other rules: every rating is made again, and what does not fit any more leaves the plan.
	if stale, err := mstore.Stale(ctx); err != nil {
		logger.Warn("age of the ratings", "err", err)
	} else if stale {
		if _, err := jobs.Insert(ctx, MatchArgs{}, nil); err != nil {
			logger.Warn("rate again", "err", err)
		}
	}
	defer func() {
		stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), cfg.ShutdownTimeout)
		defer cancel()
		if err := jobs.Stop(stop); err != nil {
			logger.Warn("queue stop", "err", err)
		}
	}()

	health := httpx.NewHealth(logger)
	health.Add("database", db.Ping(pool))
	health.Add("schema", db.SchemaCurrent(pool))
	return serveHealth(ctx, cfg, health, logger)
}

// runner: browser runner. Phase 0: self-test at start-up (Chromium starts with sandbox, a page opens),
// then ready. No database access; the runner will only talk to the gateway.
func runner(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	health := httpx.NewHealth(logger)
	selfTest := selfTestBrowser(ctx, cfg, logger)
	health.Add("browser", func(context.Context) error { return selfTest })
	if cfg.GatewayURL == nil || cfg.RunnerSecret == "" || selfTest != nil {
		logger.Info("runner leases no work: gateway URL or runner secret missing, or the browser self-test failed")
		return serveHealth(ctx, cfg, health, logger)
	}
	// The gateway sits on the internal network; everything else the runner loads goes through the egress proxy.
	transport := connecthttp.NewTransport(&http.Client{Timeout: 2 * time.Minute}, strings.TrimSuffix(cfg.GatewayURL.String(), "/"),
		connecthttp.WithReadMaxBytes(gateway.MaxMessage), connecthttp.WithSendMaxBytes(gateway.MaxMessage))
	client := runnerv1connect.NewRunnerServiceClient(connect.NewClient(transport))
	a := &agent.Agent{Client: client, Secret: cfg.RunnerSecret.Reveal(), Logger: logger,
		Prints: true, Parallel: cfg.RunnerParallel, QuestionHold: cfg.QuestionHold, Browser: browser.Options{Bin: cfg.BrowserBin, Proxy: cfg.EgressProxy}}
	ctx, stop := afterDrain(ctx, a, cfg.DrainTimeout, logger)
	defer stop()
	done := make(chan error, 1)
	go func() {
		err := a.Run(ctx)
		done <- err
		if err != nil {
			stop() // without one it was drained, and what is left ends with it
		}
	}()
	err := serveHealth(ctx, cfg, health, logger)
	stop()
	return errors.Join(err, <-done)
}

// readerRole: the reader (ADR 0041). Its Chromium answers the worker's Workday requests after a bot check, from the
// board's career page. No gateway, database or queue; nothing of the applications. Without a secret it only
// self-tests.
func readerRole(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	health := httpx.NewHealth(logger)
	selfTest := selfTestBrowser(ctx, cfg, logger)
	health.Add("browser", func(context.Context) error { return selfTest })
	if cfg.ReaderSecret == "" || selfTest != nil {
		logger.Info("reader answers nothing: reader secret missing or the browser self-test failed")
		return serveHealth(ctx, cfg, health, logger)
	}
	rd := &reader.Server{Browser: browser.Options{Bin: cfg.BrowserBin, Proxy: cfg.EgressProxy},
		Secret: cfg.ReaderSecret.Reveal(), Logger: logger}
	srv := &http.Server{Addr: cfg.ReaderAddr, Handler: rd, ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 30 * time.Second, WriteTimeout: 3 * time.Minute, IdleTimeout: 2 * time.Minute}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	go rd.Sweep(ctx)
	done := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			done <- err
			stop()
			return
		}
		done <- nil
	}()
	logger.Info("reader listening", "addr", cfg.ReaderAddr)
	err := serveHealth(ctx, cfg, health, logger)
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return errors.Join(err, srv.Shutdown(sctx), <-done)
}

func selfTestBrowser(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	b, err := browser.Launch(ctx, browser.Options{Bin: cfg.BrowserBin, Proxy: cfg.EgressProxy})
	if err != nil {
		logger.Error("browser self-test failed", "err", err)
		return err
	}
	defer func() {
		if err := b.Close(ctx); err != nil {
			logger.Warn("browser close", "err", err)
		}
	}()
	if browser.HasFlag(b.Args(), "no-sandbox") {
		return errors.New("browser runs without sandbox")
	}
	version, err := b.Version()
	if err != nil {
		logger.Error("browser self-test failed", "err", err)
		return err
	}
	page, err := b.Page(proto.TargetCreateTarget{URL: "about:blank"})
	if err != nil {
		logger.Error("browser self-test failed", "err", err)
		return err
	}
	_ = page.Close()
	logger.Info("browser self-test passed", "browser", version, "proxy", cfg.EgressProxy != nil)
	return nil
}

// migrate: apply pending migrations and exit.
func migrate(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	pool, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabasePassword, "getafjob-migrate")
	if err != nil {
		return err
	}
	defer pool.Close()
	applied, err := db.Migrate(ctx, pool)
	for _, a := range applied {
		logger.Info("migration applied", "file", a)
	}
	if err != nil {
		return err
	}
	riverVersions, err := queue.Migrate(ctx, pool)
	if err != nil {
		return err
	}
	if len(riverVersions) > 0 {
		logger.Info("queue migrations applied", "versions", riverVersions)
	}
	if err := errors.Join(db.SetRolePassword(ctx, pool, db.AppRole, cfg.DatabaseAppPassword),
		db.SetRolePassword(ctx, pool, db.BackupRole, cfg.DatabaseBackupPassword)); err != nil {
		return err
	}
	logger.Info("database schema up to date", "applied", len(applied))
	return nil
}

// serveHealth serves only /healthz and /readyz on the internal address (worker, runner).
func serveHealth(ctx context.Context, cfg config.Config, health *httpx.Health, logger *slog.Logger) error {
	mux := http.NewServeMux()
	health.Register(mux)
	return httpx.Run(ctx, httpx.NewServer(cfg.HealthAddr, httpx.SecurityHeaders(mux, false), logger),
		cfg.ShutdownTimeout, logger)
}

// devFixtureHost returns GETAFJOB_DEV_FIXTURE_HOST when the instance runs on a local address; elsewhere the setting
// is ignored, so a production instance never sends values over plain http.
func devFixtureHost(cfg config.Config, logger *slog.Logger) string {
	if cfg.DevFixtureHost == "" {
		return ""
	}
	if !cfg.Local() {
		logger.Warn("GETAFJOB_DEV_FIXTURE_HOST ignored: GETAFJOB_PUBLIC_URL is not a local address")
		return ""
	}
	return cfg.DevFixtureHost
}
