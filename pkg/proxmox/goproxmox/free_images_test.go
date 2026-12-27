/*
Copyright 2026 IONOS Cloud.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package goproxmox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/go-logr/logr/funcr"
	"github.com/luthermonson/go-proxmox"
	"github.com/stretchr/testify/require"
)

const (
	testDisk        = "shared:105/vm-105-disk-0.qcow2"
	testCloudInit   = "shared:105/vm-105-cloudinit.qcow2"
	testLocalDisk   = "local-lvm:vm-105-disk-1"
	testForeignDisk = "shared:999/vm-999-disk-0.qcow2"
	testUnusedImage = "shared:105/vm-105-disk-7.qcow2"

	sharedLockTimeout = "cfs-lock 'storage-shared' error: got lock request timeout"
	localLockTimeout  = "can't lock file '/var/lock/pve-manager/pve-storage-local-lvm' - got timeout"
)

// fakeProxmox is a Proxmox node with the VM 105. Its destroy behaves like
// qmdestroy: images it cannot remove stay behind and the VMID is freed anyway.
type fakeProxmox struct {
	mu sync.Mutex

	status map[string]any
	config map[string]any
	images map[string]int // volume ID to owner
	jobs   []map[string]any
	active []map[string]any

	// exitStatus of the removal tasks by volume ID, "OK" by default. A task
	// without an exit status keeps running.
	exitStatus map[string]string
	// cutBody is the start of the "<method> <path>" whose first answer ends early.
	cutBody string
	// answers has the HTTP status codes to answer requests with, by the start
	// of "<method> <path>". The first is used once.
	answers map[string][]int
	// onRequest is called before each request is handled.
	onRequest func(request string)

	requests  []string
	uris      []string
	destroyed bool
}

func newFakeProxmox() *fakeProxmox {
	return &fakeProxmox{
		status: map[string]any{"vmid": 105, "status": proxmox.StatusVirtualMachineStopped, "ha": map[string]any{"managed": 0}},
		config: map[string]any{
			"scsi0":   testDisk + ",size=20G",
			"scsi1":   testLocalDisk + ",size=1G",
			"ide0":    "shared:iso/user-data-105.iso,media=cdrom",
			"ide2":    testCloudInit + ",media=cdrom",
			"virtio1": testForeignDisk + ",size=1G",
			"virtio2": "/dev/disk/by-id/ata:105,size=1G",
		},
		images: map[string]int{
			testDisk: 105, testCloudInit: 105, testLocalDisk: 105, testUnusedImage: 105, testForeignDisk: 999,
		},
		exitStatus: map[string]string{},
		answers:    map[string][]int{},
	}
}

func (f *fakeProxmox) client(t *testing.T) *APIClient {
	t.Helper()

	poll, timeout := imageRemovalPollInterval, imageRemovalTimeout
	imageRemovalPollInterval, imageRemovalTimeout = time.Millisecond, 5*time.Second
	t.Cleanup(func() { imageRemovalPollInterval, imageRemovalTimeout = poll, timeout })

	server := httptest.NewServer(f)
	t.Cleanup(server.Close)

	client, err := NewAPIClient(context.Background(), logr.Discard(), server.URL)
	require.NoError(t, err)
	return client
}

func (f *fakeProxmox) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	request := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api2/json")
	f.requests = append(f.requests, request)
	f.uris = append(f.uris, r.Method+" "+r.RequestURI)
	if f.cutBody != "" && strings.HasPrefix(request, f.cutBody) {
		f.cutBody = ""
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("{"))
		return
	}
	if f.onRequest != nil {
		f.onRequest(request)
	}
	for prefix, codes := range f.answers {
		if strings.HasPrefix(request, prefix) && len(codes) > 0 {
			f.answers[prefix] = codes[1:]
			if codes[0] != http.StatusOK {
				w.WriteHeader(codes[0])
				return
			}
		}
	}

	data, code := f.handle(request, r)
	body := map[string]any{"data": data}
	if code == http.StatusBadRequest {
		body = map[string]any{"errors": data}
	}
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

func (f *fakeProxmox) handle(request string, r *http.Request) (any, int) {
	const content = "/content/"
	switch {
	case request == "GET /version":
		return map[string]any{"release": "test"}, 200
	case request == "GET /cluster/status":
		return []any{map[string]any{"name": "pve", "type": "node"}}, 200
	case request == "GET /cluster/nextid":
		if f.destroyed {
			return "105", 200
		}
		return map[string]any{"vmid": "VM 105 already exists"}, 400
	case request == "GET /cluster/replication":
		return f.jobs, 200
	case request == "GET /nodes/pve/status":
		return map[string]any{}, 200
	case request == "GET /nodes/pve/tasks":
		return f.active, 200
	case request == "GET /nodes/pve/qemu/105/status/current":
		return f.status, 200
	case request == "GET /nodes/pve/qemu/105/config":
		return f.config, 200
	case request == "POST /nodes/pve/qemu/105/status/stop":
		return "UPID:pve:1:1:1:qmstop:105:root@pam:", 200
	case request == "DELETE /nodes/pve/qemu/105":
		for volid, owner := range f.images {
			if owner == 105 && volid != testUnusedImage && f.exit(volid) == "OK" {
				delete(f.images, volid)
			}
		}
		f.destroyed = true
		return "UPID:pve:1:1:1:qmdestroy:105:root@pam:", 200
	case strings.HasPrefix(request, "DELETE /nodes/pve/storage/"):
		_, volid, _ := strings.Cut(request, content)
		if f.exit(volid) == "OK" {
			delete(f.images, volid)
		}
		return fmt.Sprintf("UPID:pve:%d:1:1:imgdel:105@", len(f.requests)) + strings.ReplaceAll(volid, ":", "!") + ":root@pam:", 200
	case strings.HasPrefix(request, "GET /nodes/pve/tasks/"):
		_, volid, _ := strings.Cut(request, "imgdel:105@")
		volid, _, _ = strings.Cut(volid, ":")
		if exit := f.exit(strings.ReplaceAll(volid, "!", ":")); exit != "" {
			return map[string]any{"status": "stopped", "exitstatus": exit}, 200
		}
		return map[string]any{"status": "running"}, 200
	case strings.HasPrefix(request, "GET /nodes/pve/storage/"):
		storage := strings.TrimSuffix(strings.TrimPrefix(request, "GET /nodes/pve/storage/"), "/content")
		if r.URL.Query().Get("content") != "images" || r.URL.Query().Get("vmid") != "105" {
			return nil, 501
		}
		list := []any{}
		for volid, owner := range f.images {
			if strings.HasPrefix(volid, storage+":") {
				list = append(list, map[string]any{"volid": volid, "vmid": owner})
			}
		}
		return list, 200
	}
	return nil, 501
}

func (f *fakeProxmox) exit(volid string) string {
	if exit, found := f.exitStatus[volid]; found {
		return exit
	}
	return "OK"
}

// removals returns the volumes whose removal was requested.
func (f *fakeProxmox) removals() []string {
	f.mu.Lock()
	defer f.mu.Unlock()

	var volids []string
	for _, request := range f.requests {
		if strings.HasPrefix(request, "DELETE /nodes/pve/storage/") {
			_, volid, _ := strings.Cut(request, "/content/")
			volids = append(volids, volid)
		}
	}
	slices.Sort(volids)
	return volids
}

// remaining returns the images on the storages.
func (f *fakeProxmox) remaining() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Sorted(maps.Keys(f.images))
}

func requireDestroyed(t *testing.T, client *APIClient) {
	t.Helper()
	task, err := client.DeleteVM(context.Background(), "pve", 105)
	require.NoError(t, err)
	require.Equal(t, "qmdestroy", task.Type)
}

func TestDeleteVM_RemovesImagesBeforeDestroy(t *testing.T) {
	pve := newFakeProxmox()
	client := pve.client(t)

	requireDestroyed(t, client)
	require.Equal(t, []string{testLocalDisk, testCloudInit, testDisk}, pve.removals())
	require.Equal(t, []string{testUnusedImage, testForeignDisk}, pve.remaining())

	_, err := client.DeleteVM(context.Background(), "pve", 105)
	require.ErrorIs(t, err, ErrVMIDFree)
}

// Regression test for https://github.com/ionos-cloud/cluster-api-provider-proxmox/issues/1000.
func TestDeleteVM_KeepsVMWhileStorageIsLocked(t *testing.T) {
	for volid, timeout := range map[string]string{testDisk: sharedLockTimeout, testLocalDisk: localLockTimeout} {
		t.Run(volid, func(t *testing.T) {
			pve := newFakeProxmox()
			pve.exitStatus[volid] = timeout
			client := pve.client(t)

			for range 2 {
				_, err := client.DeleteVM(context.Background(), "pve", 105)
				require.ErrorIs(t, err, ErrVMImagesRemain)
				// The same on every attempt, although the task IDs differ.
				require.EqualError(t, err, "VM disk images remain: timeout on the lock of the storage")
				require.False(t, pve.destroyed)
			}

			delete(pve.exitStatus, volid)
			requireDestroyed(t, client)
			require.NotContains(t, pve.remaining(), volid)
		})
	}
}

func TestDeleteVM_RetriesWithoutAnswer(t *testing.T) {
	for _, code := range []int{502, 503, 504, 595, 596, 597} {
		for _, request := range []string{
			"GET /nodes/pve/storage/shared/content",
			"DELETE /nodes/pve/storage/shared/content/" + testDisk,
			"GET /cluster/replication",
			"GET /nodes/pve/tasks",
		} {
			t.Run(fmt.Sprintf("%d %s", code, request), func(t *testing.T) {
				pve := newFakeProxmox()
				pve.answers[request] = []int{code}
				client := pve.client(t)

				_, err := client.DeleteVM(context.Background(), "pve", 105)
				require.ErrorIs(t, err, ErrVMImagesRemain)
				require.False(t, pve.destroyed)

				requireDestroyed(t, client)
				require.Equal(t, []string{testUnusedImage, testForeignDisk}, pve.remaining())
			})
		}
	}
}

func TestDeleteVM_RetriesWhenAnswerIsCutOff(t *testing.T) {
	for _, request := range []string{"GET /nodes/pve/storage/shared/content", "DELETE /nodes/pve/storage/"} {
		t.Run(request, func(t *testing.T) {
			pve := newFakeProxmox()
			pve.cutBody = request
			client := pve.client(t)

			_, err := client.DeleteVM(context.Background(), "pve", 105)
			require.ErrorIs(t, err, ErrVMImagesRemain)
			require.ErrorIs(t, err, errNoAnswer)
			require.False(t, pve.destroyed)

			requireDestroyed(t, client)
			require.Equal(t, []string{testUnusedImage, testForeignDisk}, pve.remaining())
		})
	}
}

func TestRetryReason(t *testing.T) {
	tests := map[string]struct {
		err    error
		reason error
	}{
		"deadline while reading the body":   {context.DeadlineExceeded, errNoAnswer},
		"connection lost while reading":     {&net.OpError{Op: "read", Err: errors.New("connection reset by peer")}, errNoAnswer},
		"answer cut off":                    {io.ErrUnexpectedEOF, errNoAnswer},
		"shared storage locked":             {errors.New(sharedLockTimeout), errStorageLocked},
		"local storage locked":              {errors.New(localLockTimeout), errStorageLocked},
		"lock timeout beside a final error": {errors.Join(proxmox.ErrNotAuthorized, errors.New(sharedLockTimeout)), errStorageLocked},
		"lock timeout beside a running task": {
			errors.Join(errTaskRunning, errors.New(sharedLockTimeout)), errStorageLocked,
		},
		"not permitted": {proxmox.ErrNotAuthorized, nil},
		"storage gone":  {errors.New("500 storage 'shared' does not exist"), nil},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, test.reason, retryReason(fmt.Errorf("wrapped: %w", test.err)))
		})
	}
}

func TestDeleteVM_KeepsSlashesInVolumePath(t *testing.T) {
	pve := newFakeProxmox()
	requireDestroyed(t, pve.client(t))
	require.Contains(t, pve.uris, "DELETE /api2/json/nodes/pve/storage/shared/content/"+testDisk)
}

func TestVolumePath(t *testing.T) {
	require.Equal(t, "shared:9000/base-9000-disk-0.qcow2/105/vm-105-disk-0.qcow2",
		volumePath("shared:9000/base-9000-disk-0.qcow2/105/vm-105-disk-0.qcow2"))
	require.Equal(t, "shared:105/a%3Fb%23c%252Fd%25", volumePath("shared:105/a?b#c%2Fd%"))
}

// Proxmox omits images without an error if the API token has no access to them.
func TestDeleteVM_LogsWhenNoImageIsListed(t *testing.T) {
	pve := newFakeProxmox()
	pve.images = map[string]int{}
	client := pve.client(t)
	var logs []string
	client.logger = funcr.New(func(_, args string) { logs = append(logs, args) }, funcr.Options{})

	requireDestroyed(t, client)
	require.Len(t, logs, 1)
	require.Contains(t, logs[0], "no disk image is listed")
	require.Contains(t, logs[0], testDisk)
}

func TestDeleteVM_KeepsDisksDetachedAfterListing(t *testing.T) {
	tests := map[string]struct {
		detached []string
		removed  []string
	}{
		"one disk":  {detached: []string{"scsi0"}, removed: []string{testLocalDisk, testCloudInit}},
		"all disks": {detached: []string{"scsi0", "scsi1", "ide2"}},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			pve := newFakeProxmox()
			pve.onRequest = func(request string) {
				// The first request after the listing.
				if request == "GET /cluster/replication" {
					for _, device := range test.detached {
						delete(pve.config, device)
					}
				}
			}

			// A detached disk is still listed, which must not cause a retry.
			requireDestroyed(t, pve.client(t))
			require.Equal(t, test.removed, pve.removals())
		})
	}
}

func TestDeleteVM_FailsForRunningVMWithLockedConfig(t *testing.T) {
	pve := newFakeProxmox()
	pve.status["status"] = proxmox.StatusVirtualMachineRunning
	pve.config["lock"] = "backup"

	_, err := pve.client(t).DeleteVM(context.Background(), "pve", 105)
	require.EqualError(t, err, "cannot stop vm id 105: config is locked (backup)")
	require.NotContains(t, pve.requests, "POST /nodes/pve/qemu/105/status/stop")
	require.False(t, pve.destroyed)
}

func TestDeleteVM_ToleratesUnansweredTaskPoll(t *testing.T) {
	pve := newFakeProxmox()
	pve.answers["GET /nodes/pve/tasks/"] = []int{596, 596}

	requireDestroyed(t, pve.client(t))
	require.Equal(t, []string{testUnusedImage, testForeignDisk}, pve.remaining())
}

func TestDeleteVM_RetriesWhenListingFailsAfterLockTimeout(t *testing.T) {
	pve := newFakeProxmox()
	pve.exitStatus[testDisk] = sharedLockTimeout
	pve.answers["GET /nodes/pve/storage/shared/content"] = []int{200, 500}

	_, err := pve.client(t).DeleteVM(context.Background(), "pve", 105)
	require.ErrorIs(t, err, ErrVMImagesRemain)
	require.False(t, pve.destroyed)
}

func TestDeleteVM_RetriesWhenImageIsStillListed(t *testing.T) {
	pve := newFakeProxmox()
	pve.exitStatus[testDisk] = "WARNINGS: 1"

	_, err := pve.client(t).DeleteVM(context.Background(), "pve", 105)
	require.ErrorIs(t, err, ErrVMImagesRemain)
	require.ErrorIs(t, err, errImageStillListed)
	require.False(t, pve.destroyed)
}

func TestDeleteVM_LimitsWaitForRemoval(t *testing.T) {
	pve := newFakeProxmox()
	pve.exitStatus[testDisk] = ""
	client := pve.client(t)
	imageRemovalTimeout = 200 * time.Millisecond

	start := time.Now()
	_, err := client.DeleteVM(context.Background(), "pve", 105)
	require.ErrorIs(t, err, ErrVMImagesRemain)
	require.ErrorIs(t, err, errTaskRunning)
	require.Less(t, time.Since(start), 3*time.Second)
	require.False(t, pve.destroyed)
}

func TestDeleteVM_LeavesImagesToDestroyOnFinalFailure(t *testing.T) {
	tests := map[string]func(*fakeProxmox){
		"removal not permitted": func(f *fakeProxmox) {
			f.answers["DELETE /nodes/pve/storage/"] = []int{403, 403, 403}
		},
		"listing not permitted": func(f *fakeProxmox) {
			f.answers["GET /nodes/pve/storage/"] = []int{403}
		},
		"listing fails": func(f *fakeProxmox) {
			f.answers["GET /nodes/pve/storage/"] = []int{500}
		},
		"removal task fails": func(f *fakeProxmox) {
			f.exitStatus[testDisk] = "unlink failed - Read-only file system"
		},
		"removal task not readable": func(f *fakeProxmox) {
			f.exitStatus[testDisk] = "failed"
			f.answers["GET /nodes/pve/tasks/"] = []int{403, 403, 403}
		},
	}
	for name, setup := range tests {
		t.Run(name, func(t *testing.T) {
			pve := newFakeProxmox()
			setup(pve)

			requireDestroyed(t, pve.client(t))
			require.True(t, pve.destroyed)
		})
	}
}

func TestDeleteVM_RetriesLockTimeoutBesideFinalFailure(t *testing.T) {
	pve := newFakeProxmox()
	pve.exitStatus[testDisk] = "unlink failed - Read-only file system"
	pve.exitStatus[testLocalDisk] = localLockTimeout

	_, err := pve.client(t).DeleteVM(context.Background(), "pve", 105)
	require.ErrorIs(t, err, ErrVMImagesRemain)
	require.False(t, pve.destroyed)
}

func TestDeleteVM_LeavesImagesOfGuardedVMToDestroy(t *testing.T) {
	tests := map[string]func(*fakeProxmox){
		"template":      func(f *fakeProxmox) { f.config["template"] = 1 },
		"protected":     func(f *fakeProxmox) { f.config["protection"] = 1 },
		"config locked": func(f *fakeProxmox) { f.config["lock"] = "backup" },
		"status locked": func(f *fakeProxmox) { f.status["lock"] = "suspended" },
		"paused": func(f *fakeProxmox) {
			f.status["status"], f.status["qmpstatus"] = proxmox.StatusVirtualMachineRunning, proxmox.StatusVirtualMachinePaused
		},
		"managed by HA":   func(f *fakeProxmox) { f.status["ha"] = map[string]any{"managed": 1} },
		"replicated":      func(f *fakeProxmox) { f.jobs = []map[string]any{{"id": "105-0", "guest": 105}} },
		"has active task": func(f *fakeProxmox) { f.active = []map[string]any{{"id": "105", "type": "qmclone"}} },
		"replication not readable": func(f *fakeProxmox) {
			f.answers["GET /cluster/replication"] = []int{403}
		},
		"tasks not readable": func(f *fakeProxmox) {
			f.answers["GET /nodes/pve/tasks"] = []int{500}
		},
		"state not readable": func(f *fakeProxmox) {
			f.answers["GET /nodes/pve/qemu/105/status/current"] = []int{200, 500}
		},
		"started meanwhile": func(f *fakeProxmox) {
			f.onRequest = func(request string) {
				if request == "GET /nodes/pve/storage/shared/content" {
					f.status["status"] = proxmox.StatusVirtualMachineRunning
				}
			}
		},
	}
	for name, setup := range tests {
		t.Run(name, func(t *testing.T) {
			pve := newFakeProxmox()
			setup(pve)

			requireDestroyed(t, pve.client(t))
			require.Empty(t, pve.removals())
		})
	}
}

func TestDeleteVM_IgnoresJobsAndTasksOfOtherVMs(t *testing.T) {
	pve := newFakeProxmox()
	pve.jobs = []map[string]any{{"id": "1050-0", "guest": 1050}}
	pve.active = []map[string]any{
		{"id": "1050", "type": "qmclone"},
		{"id": "1050@shared", "type": "imgdel"},
		{"id": "", "type": "vzdump"},
		{"id": "105", "type": "qmclone", "endtime": 1700000000},
	}

	requireDestroyed(t, pve.client(t))
	require.Len(t, pve.removals(), 3)
}

func TestDeleteVM_WaitsForItsPreviousTasks(t *testing.T) {
	for _, task := range []map[string]any{
		{"id": "105@shared", "type": "imgdel"},
		{"id": "105", "type": "qmstop"},
	} {
		t.Run(task["type"].(string), func(t *testing.T) {
			pve := newFakeProxmox()
			pve.active = []map[string]any{task}

			_, err := pve.client(t).DeleteVM(context.Background(), "pve", 105)
			require.ErrorIs(t, err, ErrVMImagesRemain)
			require.Empty(t, pve.removals())
			require.False(t, pve.destroyed)
		})
	}
}

func TestDeleteVM_StopsRunningVMFirst(t *testing.T) {
	pve := newFakeProxmox()
	pve.status["status"] = proxmox.StatusVirtualMachineRunning
	client := pve.client(t)

	_, err := client.DeleteVM(context.Background(), "pve", 105)
	require.ErrorIs(t, err, ErrVMStopping)
	require.Contains(t, pve.requests, "POST /nodes/pve/qemu/105/status/stop")
	require.Empty(t, pve.removals())
	require.False(t, pve.destroyed)

	pve.status["status"] = proxmox.StatusVirtualMachineStopped
	requireDestroyed(t, client)
}

func TestReferencedVolumes(t *testing.T) {
	require.Empty(t, referencedVolumes(&proxmox.VirtualMachine{VMID: 105}))

	config := &proxmox.VirtualMachineConfig{}
	require.NoError(t, json.Unmarshal([]byte(`{
		"scsihw":    "virtio-scsi-pci",
		"scsi0":     "shared:9000/base-9000-disk-0.qcow2/105/vm-105-disk-0.qcow2,size=20G",
		"scsi30":    "local-lvm:vm-105-disk-1,size=1G",
		"sata0":     "local-lvm:vm-105-disk-2,media=disk",
		"virtio0":   "/dev/disk/by-id/ata:105,size=1G",
		"virtio1":   "none",
		"virtio2":   "local-lvm:../../../qemu/999",
		"virtio3":   "shared:105/../../999/vm-105-disk-9.qcow2",
		"virtio4":   "..:vm-105-disk-9",
		"virtio5":   ".:vm-105-disk-9",
		"ide0":      "local:iso/user-data-105.iso,media=cdrom",
		"ide1":      "local-lvm:vm-105-disk-3,media=cdrom",
		"ide2":      "local-lvm:vm-105-cloudinit,media=cdrom,size=4M",
		"ide3":      "local-lvm:vm-999-cloudinit,media=cdrom,size=4M",
		"efidisk0":  "local-lvm:vm-105-disk-4,efitype=4m,size=4M",
		"tpmstate0": "local-lvm:vm-105-disk-5,size=4M,version=v2.0",
		"unused0":   "local-lvm:vm-105-disk-6"
	}`), config))

	require.ElementsMatch(t, []string{
		"shared:9000/base-9000-disk-0.qcow2/105/vm-105-disk-0.qcow2",
		"local-lvm:vm-105-disk-1",
		"local-lvm:vm-105-disk-2",
		"local-lvm:vm-105-cloudinit",
		"local-lvm:vm-105-disk-4",
		"local-lvm:vm-105-disk-5",
		"local-lvm:vm-105-disk-6",
	}, referencedVolumes(&proxmox.VirtualMachine{VMID: 105, VirtualMachineConfig: config}).UnsortedList())
}
