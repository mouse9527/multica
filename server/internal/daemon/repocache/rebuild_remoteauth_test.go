// Added by the mouse9527/multica fork (M-1008): cache-owned jobs (M-161) carry
// the remote credentials of the request that started them.

package repocache

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// gitCloneBareFullContext is the full clone upstream's remoteauth_test.go
// calls. The fork's only clone is cloneBareContext, behind gitCloneBareContext.
func gitCloneBareFullContext(ctx context.Context, url, dest string) error {
	return gitCloneBareContext(ctx, url, dest)
}

// privateRemote serves a filter-capable repository over HTTP to requests that
// carry the token, and refuses every other one.
type privateRemote struct {
	url   string
	seed  string
	bare  string
	token string
}

func newPrivateRemote(t *testing.T) *privateRemote {
	t.Helper()
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not available")
	}
	isolateRemoteAuthGitConfig(t)

	root := t.TempDir()
	r := &privateRemote{
		seed:  t.TempDir(),
		bare:  filepath.Join(root, "acme", "demo.git"),
		token: "ghs_job_secret",
	}
	r.git(t, "init", "-q", "-b", "main", r.seed)
	r.commit(t, "first")
	r.git(t, "clone", "-q", "--bare", r.seed, r.bare)
	r.git(t, "-C", r.bare, "config", "uploadpack.allowFilter", "true")
	r.git(t, "-C", r.bare, "config", "uploadpack.allowAnySHA1InWant", "true")

	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+r.token))
	backend := &cgi.Handler{
		Path: gitPath,
		Args: []string{"http-backend"},
		Env:  []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != want {
			w.Header().Set("WWW-Authenticate", `Basic realm="private"`)
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, req)
	}))
	t.Cleanup(srv.Close)
	r.url = srv.URL + "/acme/demo.git"
	return r
}

func (r *privateRemote) git(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// commit records a new version of README.md in the seed repository.
func (r *privateRemote) commit(t *testing.T, version string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(r.seed, "README.md"), []byte(version+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.git(t, "-C", r.seed, "add", "README.md")
	r.git(t, "-C", r.seed, "-c", "user.name=T", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "-m", version)
}

func (r *privateRemote) push(t *testing.T) string {
	t.Helper()
	r.git(t, "-C", r.seed, "push", "-q", r.bare, "main")
	return r.git(t, "-C", r.seed, "rev-parse", "HEAD")
}

func (r *privateRemote) authed(ctx context.Context) context.Context {
	return WithRemoteAuth(ctx, func(_ context.Context, remoteURL string) (string, string, bool) {
		return "x-access-token", r.token, remoteURL == r.url
	})
}

// waitForFiles waits for the default branch's files, which a blobless build
// starts downloading in the background, so no job outlives the test.
func (r *privateRemote) waitForFiles(t *testing.T, cache *Cache, barePath string) {
	t.Helper()
	if err := cache.ensureCheckoutBlobsContext(r.authed(t.Context()), r.url, barePath, "origin/main"); err != nil {
		t.Fatalf("download the default branch's files: %v", err)
	}
}

// A build outlives the request that started it, so the credentials have to
// live in the job: here the request is gone before the clone starts.
func TestBuildKeepsCredentialsAfterTheRequestIsGone(t *testing.T) {
	remote := newPrivateRemote(t)
	cache := New(t.TempDir(), testLogger())
	cache.SetPartialClone(true)
	lock := cache.lockForRepo(filepath.Join(cache.root, "ws-1", bareDirName(remote.url)))
	lock.Lock()

	ctx, cancel := context.WithCancel(remote.authed(t.Context()))
	job := cache.startBuild(ctx, "ws-1", remote.url)
	cancel()
	lock.Unlock()

	select {
	case <-job.done:
	case <-t.Context().Done():
		t.Fatal("build did not finish")
	}
	if job.err != nil {
		t.Fatalf("build lost the request's credentials: %v", job.err)
	}
	barePath := cache.Lookup("ws-1", remote.url)
	if barePath == "" {
		t.Fatal("cache missing after the build finished")
	}
	remote.waitForFiles(t, cache, barePath)
}

// A checkout with credentials that joins a build started without any (the
// background workspace sync) builds again instead of reporting that failure.
func TestBuildWithCredentialsRetriesAJobWithoutThem(t *testing.T) {
	remote := newPrivateRemote(t)
	cache := New(t.TempDir(), testLogger())
	lock := cache.lockForRepo(filepath.Join(cache.root, "ws-1", bareDirName(remote.url)))
	lock.Lock()
	plain := cache.startBuild(t.Context(), "ws-1", remote.url)

	joined := make(chan error, 1)
	go func() { joined <- cache.BuildContext(remote.authed(t.Context()), "ws-1", remote.url) }()
	// Give the caller time to join. If it is late it starts its own build,
	// which makes the test weaker, never flaky.
	time.Sleep(100 * time.Millisecond)
	lock.Unlock()

	if err := <-joined; err != nil {
		t.Fatalf("build with credentials failed: %v", err)
	}
	<-plain.done
	if plain.err == nil {
		t.Fatal("the build without credentials succeeded; the remote is not private")
	}
	if cache.Lookup("ws-1", remote.url) == "" {
		t.Fatal("cache missing after the build with credentials")
	}

	// Without credentials the failure is final.
	other := New(t.TempDir(), testLogger())
	if err := other.BuildContext(t.Context(), "ws-1", remote.url); err == nil {
		t.Fatal("build without credentials succeeded")
	}
}

// The refresh fetch and the download of a blobless cache's files authenticate
// too, and a checkout retries a file download that was started without
// credentials.
func TestCheckoutWithCredentialsRetriesAFileDownloadWithoutThem(t *testing.T) {
	slow := installSlowBlobFetch(t)
	remote := newPrivateRemote(t)
	cache := New(t.TempDir(), testLogger())
	cache.SetPartialClone(true)
	ctx := remote.authed(t.Context())
	if err := cache.BuildContext(ctx, "ws-1", remote.url); err != nil {
		t.Fatalf("build: %v", err)
	}
	barePath := cache.Lookup("ws-1", remote.url)
	if !isPartialClone(barePath) {
		t.Fatal("cache is not a partial clone; there is no file download to test")
	}
	remote.waitForFiles(t, cache, barePath)

	remote.commit(t, "second")
	commit := remote.push(t)
	if err := gitFetchContext(withRemoteAuthForCache(ctx, barePath), barePath); err != nil {
		t.Fatalf("refresh fetch: %v", err)
	}

	release := slow.closeGateLater()
	plain := cache.startBlobFetch(t.Context(), barePath, commit)
	type checkout struct {
		result *WorktreeResult
		err    error
	}
	done := make(chan checkout, 1)
	workDir := t.TempDir()
	go func() {
		result, err := cache.CreateWorktreeContext(ctx, WorktreeParams{
			WorkspaceID: "ws-1",
			RepoURL:     remote.url,
			WorkDir:     workDir,
			AgentName:   "tester",
			TaskID:      "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
		})
		done <- checkout{result, err}
	}()
	// As above: a late caller only makes the test weaker.
	time.Sleep(300 * time.Millisecond)
	release()

	got := <-done
	if got.err != nil {
		t.Fatalf("checkout: %v", got.err)
	}
	if got.result.FetchError != "" {
		t.Fatalf("checkout refresh fetch: %s", got.result.FetchError)
	}
	<-plain.done
	if plain.err == nil {
		t.Fatal("the download without credentials succeeded; the remote is not private")
	}
	data, err := os.ReadFile(filepath.Join(got.result.Path, "README.md"))
	if err != nil || string(data) != "second\n" {
		t.Fatalf("README.md = %q, %v; want the new version", data, err)
	}
}

// Git output of a job's fetch and file download goes into errors and logs.
func TestJobErrorsDoNotCarryCredentials(t *testing.T) {
	remote := newPrivateRemote(t)
	cache := New(t.TempDir(), testLogger())
	cache.SetPartialClone(true)
	if err := cache.BuildContext(remote.authed(t.Context()), "ws-1", remote.url); err != nil {
		t.Fatalf("build: %v", err)
	}
	barePath := cache.Lookup("ws-1", remote.url)
	remote.waitForFiles(t, cache, barePath)

	// A remote that echoes the credential back, as a misbehaving proxy might.
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("denied for " + r.Header.Get("Authorization") + "\n"))
	}))
	t.Cleanup(echo.Close)
	echoURL := echo.URL + "/acme/demo.git"
	remote.git(t, "-C", barePath, "config", "remote.origin.url", echoURL)
	ctx := tokenContext(echoURL, remote.token)

	basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + remote.token))
	fetchOut, fetchErr := runGitFetchOutputContext(ctx, barePath)
	blobOut, blobErr := runBlobFetchContext(ctx, barePath, []string{strings.Repeat("0", 39) + "1"}, time.Minute)
	if fetchErr == nil || blobErr == nil {
		t.Fatalf("fetches of a refusing remote succeeded: %v, %v", fetchErr, blobErr)
	}
	for name, out := range map[string][]byte{"fetch": fetchOut, "file download": blobOut} {
		if !strings.Contains(string(out), "denied for Basic [REDACTED]") {
			t.Fatalf("%s output lacks the remote's message with the credential removed:\n%s", name, out)
		}
		if strings.Contains(string(out), basic) || strings.Contains(string(out), remote.token) {
			t.Fatalf("%s output carries the credential:\n%s", name, out)
		}
	}
}
