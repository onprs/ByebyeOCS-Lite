// Command byebyeocs-lite 启动轻量高性能的个人托管学习通刷课与题库服务。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	chaoxing "github.com/onprs/ByebyeOCS-Chaoxing"
	"github.com/onprs/ByebyeOCS-Lite/internal/accounts"
	"github.com/onprs/ByebyeOCS-Lite/internal/api"
	"github.com/onprs/ByebyeOCS-Lite/internal/auth"
	"github.com/onprs/ByebyeOCS-Lite/internal/config"
	"github.com/onprs/ByebyeOCS-Lite/internal/crypto"
	"github.com/onprs/ByebyeOCS-Lite/internal/events"
	"github.com/onprs/ByebyeOCS-Lite/internal/runner"
	"github.com/onprs/ByebyeOCS-Lite/internal/store"
	"github.com/onprs/ByebyeOCS-Lite/internal/tikumgr"
	"gopkg.in/yaml.v3"
)

var version = "0.1.0"

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	args := os.Args[1:]
	if len(args) > 0 {
		switch args[0] {
		case "help", "-h", "--help":
			printUsage()
			return
		case "version", "-v", "--version":
			fmt.Printf("ByebyeOCS-Lite %s\n", version)
			return
		case "init-config":
			if err := runInitConfig(args[1:]); err != nil {
				if errors.Is(err, flag.ErrHelp) {
					return
				}
				fmt.Fprintf(os.Stderr, "生成配置失败: %v\n", err)
				os.Exit(1)
			}
			return
		case "reset-password":
			if err := runResetPassword(args[1:]); err != nil {
				if errors.Is(err, flag.ErrHelp) {
					return
				}
				fmt.Fprintf(os.Stderr, "重置密码失败: %v\n", err)
				os.Exit(1)
			}
			return
		case "serve":
			args = args[1:]
		}
	}

	if err := runServe(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		slog.Error("服务运行异常退出", "error", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Printf(`ByebyeOCS-Lite %s - 轻量级个人托管学习通刷课与题库系统

用法:
  byebyeocs-lite [serve] [-config config.yaml] [-listen 127.0.0.1:8080] [-data ./data]
  byebyeocs-lite init-config [-out config.yaml] [-force]
  byebyeocs-lite reset-password [-config config.yaml] [-data ./data] -password "<新密码>"
  byebyeocs-lite version
`, version)
}

func runInitConfig(args []string) error {
	fs := flag.NewFlagSet("init-config", flag.ContinueOnError)
	out := fs.String("out", "config.yaml", "输出配置文件路径")
	force := fs.Bool("force", false, "覆盖已存在的配置文件")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !*force {
		if _, err := os.Stat(*out); err == nil {
			return fmt.Errorf("文件 %s 已存在，如需覆盖请追加 -force", *out)
		}
	}
	raw, err := yaml.Marshal(config.Defaults())
	if err != nil {
		return err
	}
	if err := os.WriteFile(*out, raw, 0o600); err != nil {
		return err
	}
	fmt.Printf("已写入默认配置文件: %s\n", *out)
	return nil
}

func runResetPassword(args []string) error {
	fs := flag.NewFlagSet("reset-password", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "配置文件路径")
	dataDir := fs.String("data", "", "数据目录（覆盖配置）")
	password := fs.String("password", "", "新的管理员密码（至少 8 位）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*password) == "" {
		return errors.New("请通过 -password 指定至少 8 位的新密码")
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	if strings.TrimSpace(*dataDir) != "" {
		cfg.Storage.DataDir = strings.TrimSpace(*dataDir)
	}
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		return err
	}
	defer st.Close()

	authSvc := auth.NewService(st, auth.Options{SessionTTL: cfg.SessionTTL()})
	if err := authSvc.ForceSetPassword(context.Background(), *password); err != nil {
		return err
	}
	fmt.Println("管理员密码已重置，所有历史登录会话已失效。")
	return nil
}

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "可选 YAML 配置文件路径")
	listen := fs.String("listen", "", "监听地址（如 127.0.0.1:8080 或 0.0.0.0:8080）")
	dataDir := fs.String("data", "", "数据存储目录（默认 ./data）")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	if strings.TrimSpace(*listen) != "" {
		cfg.Server.Listen = strings.TrimSpace(*listen)
	}
	if strings.TrimSpace(*dataDir) != "" {
		cfg.Storage.DataDir = strings.TrimSpace(*dataDir)
	}
	if err := cfg.Validate(); err != nil {
		return err
	}

	keyBytes, err := crypto.LoadOrCreateMasterKey(cfg.MasterKeyPath())
	if err != nil {
		return err
	}
	cipher, err := crypto.NewCipher(keyBytes)
	if err != nil {
		return err
	}

	st, err := store.Open(cfg.DBPath())
	if err != nil {
		return err
	}
	defer st.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	authSvc := auth.NewService(st, auth.Options{
		SessionTTL:     cfg.SessionTTL(),
		SecureCookie:   cfg.Server.SecureCookie,
		TrustedOrigins: cfg.Server.TrustedOrigins,
	})
	// 支持容器或自动化部署通过环境变量预设初始管理员密码
	if envPass := strings.TrimSpace(os.Getenv("BYEBYEOCS_ADMIN_PASSWORD")); envPass != "" {
		initialized, err := authSvc.IsInitialized(ctx)
		if err != nil {
			return err
		}
		if !initialized {
			if err := authSvc.ForceSetPassword(ctx, envPass); err != nil {
				return fmt.Errorf("通过环境变量初始化管理员密码失败: %w", err)
			}
			slog.Info("已通过环境变量 BYEBYEOCS_ADMIN_PASSWORD 初始化管理员密码")
		}
	}

	pacing, err := runner.NewRuntimeController(ctx, st, cfg)
	if err != nil {
		return err
	}

	bus := events.NewBus()

	// 初始化学习通核心：账户资料探针 + 身份核验器 + 只读平台适配器 + 原生 HTTP 执行器
	probe, err := chaoxing.NewProfileSubjectProbe(chaoxing.ProfileProbeOptions{
		Enabled:            true,
		AccountURL:         cfg.Learning.SubjectProbeURL,
		SchoolURL:          cfg.Learning.SchoolProbeURL,
		Namespace:          "chaoxing-personal",
		EvidenceRef:        "byebyeocs-lite-selfhost",
		TTL:                time.Duration(cfg.Learning.SubjectTTLHours) * time.Hour,
		MinRequestInterval: pacing.RequestInterval(),
		Runtime:            pacing,
		AllowFakeIP:        cfg.Learning.AllowFakeIP,
	})
	if err != nil {
		return fmt.Errorf("初始化学习通身份探针失败: %w", err)
	}

	verifierOpts := chaoxing.VerifierOptions{
		Enabled:            true,
		LoginEnabled:       true,
		ReadOnlyAuthorized: true,
		Namespace:          "chaoxing-personal",
		EvidenceRef:        "byebyeocs-lite-selfhost",
		SubjectProbe:       probe,
		Runtime:            pacing,
	}
	verifierOpts.AllowFakeIP = cfg.Learning.AllowFakeIP
	verifier, err := chaoxing.NewVerifier(verifierOpts)
	if err != nil {
		return fmt.Errorf("初始化学习通登录核验器失败: %w", err)
	}

	platformOpts := chaoxing.Options{
		ReadOnlyEnabled:     true,
		RequestInterval:     pacing.RequestInterval(),
		DiscoverConcurrency: pacing.ChapterConcurrency(),
		Runtime:             pacing,
	}
	platformOpts.AllowFakeIP = cfg.Learning.AllowFakeIP
	platform, err := chaoxing.NewPlatform(platformOpts)
	if err != nil {
		return fmt.Errorf("初始化学习通平台适配器失败: %w", err)
	}
	platform.SetResourceCache(st.NewResourceCache())

	execOpts := chaoxing.HTTPExecutorOptions{
		Enabled:         true,
		Authorized:      true,
		Concurrency:     256, // 上限交由 Scheduler 动态控制，支持运行中无重启热扩容
		RequestInterval: pacing.RequestInterval(),
		Runtime:         pacing,
	}
	execOpts.AllowFakeIP = cfg.Learning.AllowFakeIP
	mediaExecutor, err := chaoxing.NewHTTPExecutor(execOpts)
	if err != nil {
		return fmt.Errorf("初始化学习通原生 HTTP 执行器失败: %w", err)
	}

	tikuManager, err := tikumgr.NewManager(ctx, st, cipher, cfg.Tiku, pacing, tikumgr.Options{})
	if err != nil {
		return err
	}

	var sched *runner.Scheduler
	accSvc := accounts.NewService(st, cipher, verifier, platform, bus, func() {
		if sched != nil {
			sched.Wake()
		}
	})
	sched = runner.NewScheduler(st, accSvc, platform, mediaExecutor, tikuManager, pacing, bus)

	pacing.SetOnChange(func(_ store.RuntimeSettings) {
		sched.Wake()
		_ = tikuManager.ReloadRegistry(context.Background())
	})

	if err := sched.Start(ctx); err != nil {
		return err
	}

	httpServer := &http.Server{
		Addr: cfg.Server.Listen,
		Handler: api.NewServer(api.Dependencies{
			Version:   version,
			Store:     st,
			Auth:      authSvc,
			Accounts:  accSvc,
			Scheduler: sched,
			Pacing:    pacing,
			Tiku:      tikuManager,
			Bus:       bus,
		}),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	listener, err := net.Listen("tcp", cfg.Server.Listen)
	if err != nil {
		sched.Stop(5 * time.Second)
		return fmt.Errorf("监听 %s 失败: %w", cfg.Server.Listen, err)
	}

	errCh := make(chan error, 1)
	go func() {
		slog.Info("ByebyeOCS-Lite 已启动",
			"version", version,
			"listen", listener.Addr().String(),
			"data_dir", cfg.Storage.DataDir,
		)
		if serveErr := httpServer.Serve(listener); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		slog.Info("收到停止信号，正在优雅收尾在途任务…")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_ = httpServer.Shutdown(shutdownCtx)
		cancel()
		sched.Stop(10 * time.Second)
		slog.Info("服务已安全退出")
		return nil
	case serveErr := <-errCh:
		sched.Stop(5 * time.Second)
		return serveErr
	}
}
