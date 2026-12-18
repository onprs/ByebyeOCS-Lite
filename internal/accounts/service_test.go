package accounts

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	chaoxing "github.com/onprs/ByebyeOCS-Chaoxing"
	"github.com/onprs/ByebyeOCS-Lite/internal/crypto"
	"github.com/onprs/ByebyeOCS-Lite/internal/events"
	"github.com/onprs/ByebyeOCS-Lite/internal/store"
)

type stubVerifier struct {
	fn func(ctx context.Context, creds chaoxing.Credentials) (chaoxing.VerifiedSubject, error)
}

func (v stubVerifier) Verify(ctx context.Context, creds chaoxing.Credentials) (chaoxing.VerifiedSubject, error) {
	return v.fn(ctx, creds)
}

type stubPlatform struct {
	listFn     func(ctx context.Context, sessionBytes []byte) ([]chaoxing.PlatformCourse, error)
	discoverFn func(ctx context.Context, sessionBytes []byte, course chaoxing.PlatformCourseRef, hint chaoxing.CourseStructureHint) (chaoxing.PlatformCourseSnapshot, error)
}

func (p stubPlatform) ListCourses(ctx context.Context, sessionBytes []byte) ([]chaoxing.PlatformCourse, error) {
	return p.listFn(ctx, sessionBytes)
}

func (p stubPlatform) DiscoverCourseWithHint(ctx context.Context, sessionBytes []byte, course chaoxing.PlatformCourseRef, hint chaoxing.CourseStructureHint) (chaoxing.PlatformCourseSnapshot, error) {
	return p.discoverFn(ctx, sessionBytes, course, hint)
}

func (p stubPlatform) FetchCourseCover(context.Context, string) (chaoxing.CourseCoverImage, error) {
	return chaoxing.CourseCoverImage{}, nil
}

func TestAccountAddDecryptSyncAndFatalErrorHandling(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "acc.db"))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	defer st.Close()

	key, _ := crypto.LoadOrCreateMasterKey(filepath.Join(dir, "master.key"))
	cipher, _ := crypto.NewCipher(key)
	bus := events.NewBus()

	verifier := stubVerifier{
		fn: func(_ context.Context, creds chaoxing.Credentials) (chaoxing.VerifiedSubject, error) {
			return chaoxing.VerifiedSubject{
				Subject:     "uid-8899",
				Namespace:   "chaoxing-personal",
				DisplayName: "张三",
				School:      creds.School,
				Session:     []byte(`{"uid":"8899"}`),
				ExpiresAt:   time.Now().Add(24 * time.Hour),
			}, nil
		},
	}

	failSync := false
	platform := stubPlatform{
		listFn: func(context.Context, []byte) ([]chaoxing.PlatformCourse, error) {
			if failSync {
				return nil, chaoxing.Fail(chaoxing.FailureIdentityInvalid, "会话已过期")
			}
			return []chaoxing.PlatformCourse{
				{ExternalCourseID: "c1", ExternalClassID: "cls1", CPI: "cpi1", Title: "操作系统", PlatformState: "active"},
			}, nil
		},
		discoverFn: func(context.Context, []byte, chaoxing.PlatformCourseRef, chaoxing.CourseStructureHint) (chaoxing.PlatformCourseSnapshot, error) {
			return chaoxing.PlatformCourseSnapshot{
				Title: "操作系统",
				Chapters: []chaoxing.PlatformChapter{
					{
						ExternalID: "ch-1",
						Title:      "进程管理",
						SortOrder:  1,
						Attachments: []chaoxing.PlatformAttachment{
							{ObjectID: "obj1", TaskPointID: "tp1", Kind: "video", Title: "导学", DurationSeconds: 60, SortOrder: 1},
						},
					},
				},
			}, nil
		},
	}

	svc := NewService(st, cipher, verifier, platform, bus, nil)
	acc, err := svc.AddOrRefresh(ctx, AddOrRefreshInput{
		School:   "测试大学",
		Account:  "13800138000",
		Password: "password123",
	})
	if err != nil {
		t.Fatalf("添加账号失败: %v", err)
	}
	if acc.AccountHint != "138*****000" {
		t.Fatalf("账号脱敏异常: %s", acc.AccountHint)
	}

	plain, gotAcc, err := svc.DecryptSession(ctx, acc.ID)
	if err != nil || string(plain) != `{"uid":"8899"}` || gotAcc.Subject != "uid-8899" {
		t.Fatalf("解密会话异常: plain=%q acc=%+v err=%v", plain, gotAcc, err)
	}

	if err := svc.SyncNow(ctx, acc.ID); err != nil {
		t.Fatalf("同步课程失败: %v", err)
	}
	courses, err := st.ListCourses(ctx, acc.ID)
	if err != nil || len(courses) != 1 || courses[0].TotalTasks != 1 {
		t.Fatalf("同步后课程快照异常: %+v / %v", courses, err)
	}

	// 致命身份异常应当把账号状态改为 identity_invalid
	failSync = true
	if err := svc.SyncNow(ctx, acc.ID); err == nil {
		t.Fatal("会话过期时 SyncNow 应返回错误")
	}
	updatedAcc, err := st.GetAccount(ctx, acc.ID)
	if err != nil || updatedAcc.Status != "identity_invalid" {
		t.Fatalf("致命错误后账号状态预期 identity_invalid，实际: %+v / %v", updatedAcc, err)
	}
}
