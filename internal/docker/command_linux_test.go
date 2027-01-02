package docker

import (
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// What an agent or a project sets for Docker must not lead `docker` anywhere else, and only Outpost says that somebody allowed it to push.
func TestTheEnvironmentOfDocker(t *testing.T) {
	home := t.TempDir()
	for name, value := range map[string]string{
		"HOME": home, "DOCKER_HOST": "tcp://10.0.0.1:2375", "DOCKER_CONTEXT": "prod", "BUILDX_BUILDER": "far", "BUILDX_CONFIG": "/elsewhere", "DOCKER_TLS_VERIFY": "1", "DOCKER_CERT_PATH": "/certs",
		"DOCKER_CUSTOM_HEADERS": header + "=made up", "DOCKER_CONFIG": "", Asked: "", Began: "", "OF_THE_PROJECT": "stays",
	} {
		t.Setenv(name, value)
	}
	is := func(p plan) map[string]string {
		t.Helper()
		env, err := environment(p)
		if err != nil {
			t.Fatal(err)
		}
		all := map[string]string{}
		for _, e := range env {
			name, value, _ := strings.Cut(e, "=")
			if _, twice := all[name]; twice && (strings.HasPrefix(name, "DOCKER_") || strings.HasPrefix(name, "BUILDX_")) {
				t.Errorf("%s is there twice", name)
			}
			all[name] = value
		}
		if all["DOCKER_HOST"] != address() || !strings.HasPrefix(all["DOCKER_HOST"], "unix://"+home) || !strings.HasPrefix(all["BUILDX_CONFIG"], home) || all["OF_THE_PROJECT"] != "stays" {
			t.Errorf("%q", env)
		}
		for _, name := range []string{"DOCKER_CONTEXT", "BUILDX_BUILDER", "DOCKER_TLS_VERIFY", "DOCKER_CERT_PATH"} {
			if value, there := all[name]; there {
				t.Errorf("%s=%s", name, value)
			}
		}
		return all
	}

	all := is(plan{})
	if headers, there := all["DOCKER_CUSTOM_HEADERS"]; there || all["DOCKER_CONFIG"] != filepath.Join(home, ".docker") {
		t.Error(headers, all["DOCKER_CONFIG"])
	}
	t.Setenv(Asked, "secret")
	if got := is(plan{})["DOCKER_CUSTOM_HEADERS"]; got != header+"=secret" {
		t.Error(got)
	}
	t.Setenv("DOCKER_CONFIG", "/of/cdk")
	if got := is(plan{login: true})["DOCKER_CONFIG"]; got != "/of/cdk" {
		t.Error("a program with a folder of its own logs in there:", got)
	}
	if got := is(plan{config: "/said"})["DOCKER_CONFIG"]; got != "/said" {
		t.Error(got)
	}
}

// A login for a registry goes with the command that it is in. When nobody knows which one that is, there is none, and it isn't kept in the home folder instead.
func TestALoginNeedsItsCommand(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DOCKER_CONFIG", "")
	over := exec.Command("true")
	if err := over.Run(); err != nil {
		t.Skip(err)
	}
	for _, began := range []string{"", "some", strconv.Itoa(over.Process.Pid)} {
		t.Setenv(Began, began)
		if env, err := environment(plan{login: true}); err == nil {
			t.Errorf("%q: %q", began, env)
		}
		if _, err := environment(plan{}); err != nil {
			t.Errorf("%q: without a login it needs none: %v", began, err)
		}
	}
}
