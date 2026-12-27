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
	"io/fs"
	"net"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/luthermonson/go-proxmox"
	"k8s.io/apimachinery/pkg/util/sets"
)

var (
	// Has to exceed the 10 seconds that Proxmox waits for a storage lock.
	imageRemovalTimeout = 20 * time.Second

	imageRemovalPollInterval = time.Second

	errTaskRunning      = errors.New("task is still running")
	errStorageLocked    = errors.New("timeout on the lock of the storage")
	errNoAnswer         = errors.New("no answer from the Proxmox node")
	errImageStillListed = errors.New("image is still listed after its removal")
)

// freeVMImages removes the disk images of a stopped VM before its destroy, which
// frees the VMID even if it leaves images behind because of a storage lock timeout.
//
// It returns ErrVMImagesRemain if another attempt can succeed. Other failures
// leave the images to the destroy, so that they cannot block the deletion forever.
func (c *APIClient) freeVMImages(ctx context.Context, vm *proxmox.VirtualMachine) error {
	ctx, cancel := context.WithTimeout(ctx, imageRemovalTimeout)
	defer cancel()

	err := c.removeVMImages(ctx, vm)
	if err == nil {
		return nil
	}
	if reason := retryReason(err); reason != nil {
		c.logger.Info("keeping the VM to retry the removal of its disk images", "vmID", vm.VMID, "reason", err.Error())
		// The error ends up in a condition, where details such as task IDs would
		// change on every attempt and trigger the next reconcile right away.
		return fmt.Errorf("%w: %w", ErrVMImagesRemain, reason)
	}

	c.logger.Info("leaving disk images to the VM destroy", "vmID", vm.VMID, "reason", err.Error())
	return nil
}

func (c *APIClient) removeVMImages(ctx context.Context, vm *proxmox.VirtualMachine) error {
	volumes := referencedVolumes(vm)

	images, err := c.listVMImages(ctx, vm, volumes)
	if err != nil {
		return err
	}
	if len(images) == 0 {
		if volumes.Len() > 0 {
			// Proxmox also omits images that the API token has no access to.
			c.logger.Info("no disk image is listed for the volumes in the VM config", "vmID", vm.VMID, "volumes", sets.List(volumes))
		}
		return nil
	}

	// Checked last, to keep the time between the check and the removal short.
	if err := c.checkImagesRemovable(ctx, vm); err != nil {
		return err
	}

	// The check reloads the config. A disk detached since the listing must not be removed.
	volumes = referencedVolumes(vm)
	images = slices.DeleteFunc(images, func(volid string) bool { return !volumes.Has(volid) })
	if len(images) == 0 {
		return errors.New("VM config no longer references the listed images")
	}

	failures := c.removeImages(ctx, vm.Node, images)

	// The listing decides what is left, not the outcome of the tasks.
	left, err := c.listVMImages(ctx, vm, volumes)
	if err != nil {
		for _, failure := range failures {
			err = errors.Join(err, failure)
		}
		return err
	}
	for _, volid := range left {
		failure := failures[volid]
		if failure == nil {
			failure = errImageStillListed
		}
		err = errors.Join(err, fmt.Errorf("cannot remove %s: %w", volid, failure))
	}
	return err
}

// checkImagesRemovable returns an error unless the VM is stopped and Proxmox
// would accept its destroy. The storage API checks neither.
func (c *APIClient) checkImagesRemovable(ctx context.Context, vm *proxmox.VirtualMachine) error {
	var jobs []*proxmox.ReplicationJob
	if err := c.Get(ctx, "/cluster/replication", &jobs); err != nil {
		return fmt.Errorf("cannot list replication jobs: %w", err)
	}
	for _, job := range jobs {
		if uint64(job.Guest) == uint64(vm.VMID) {
			return errors.New("VM is replicated")
		}
	}

	node := (&proxmox.Node{}).New(c.Client, vm.Node)
	// The default limit is 50 tasks, too low for a busy node.
	tasks, err := node.Tasks(ctx, &proxmox.NodeTasksOptions{Source: "active", Limit: 1000})
	if err != nil {
		return fmt.Errorf("cannot list active tasks: %w", err)
	}
	for _, task := range tasks {
		// The ID of an image removal task is "<vmid>@<storage>".
		owner, _, isRemoval := strings.Cut(task.ID, "@")
		if owner != fmt.Sprint(vm.VMID) || !task.EndTime.IsZero() {
			continue
		}
		// Started by a previous DeleteVM call.
		if isRemoval || task.Type == "qmstop" {
			return fmt.Errorf("task %s: %w", task.UPID, errTaskRunning)
		}
		return fmt.Errorf("VM has the active task %s", task.UPID)
	}

	if err := vm.Ping(ctx); err != nil {
		return fmt.Errorf("cannot get VM state: %w", err)
	}
	config := vm.VirtualMachineConfig
	switch {
	case vm.Status != proxmox.StatusVirtualMachineStopped:
		return fmt.Errorf("VM is %s", vm.Status)
	case bool(config.Template):
		return errors.New("VM is a template")
	case bool(config.Protection):
		return errors.New("VM is protected")
	case config.Lock != "" || vm.Lock != "":
		return errors.New("VM is locked")
	case vm.HA.Managed != 0:
		return errors.New("VM is managed by HA")
	}
	return nil
}

// referencedVolumes returns the IDs of the volumes that the VM's config uses
// as disks. Like the destroy, it ignores host devices and CD-ROMs other than
// the VM's cloud-init drive.
func referencedVolumes(vm *proxmox.VirtualMachine) sets.Set[string] {
	volumes := sets.New[string]()
	config := vm.VirtualMachineConfig
	if config == nil {
		return volumes
	}

	drives := []string{config.EFIDisk0, config.TPMState0}
	for _, drive := range config.MergeDisks() {
		drives = append(drives, drive)
	}
	for _, drive := range config.Unuseds {
		drives = append(drives, drive)
	}

	cloudInit := fmt.Sprintf("vm-%d-cloudinit", vm.VMID)
	for _, drive := range drives {
		options := strings.Split(drive, ",")
		volid := options[0]
		_, volume, found := strings.Cut(volid, ":")
		// Skips host devices, and anything that could leave the storage's API path.
		if !found || !fs.ValidPath(strings.Replace(volid, ":", "/", 1)) {
			continue
		}
		name, _, _ := strings.Cut(path.Base(volume), ".")
		if sets.New(options[1:]...).Has("media=cdrom") && name != cloudInit {
			continue
		}
		volumes.Insert(volid)
	}
	return volumes
}

// listVMImages returns those of the volumes that their storage lists as disk
// images owned by the VM.
func (c *APIClient) listVMImages(ctx context.Context, vm *proxmox.VirtualMachine, volumes sets.Set[string]) ([]string, error) {
	storages := sets.New[string]()
	for volid := range volumes {
		storages.Insert(volumeStorage(volid))
	}

	var images []string
	for _, storage := range sets.List(storages) {
		var content []*proxmox.StorageContent
		err := c.Get(ctx, fmt.Sprintf("/nodes/%s/storage/%s/content?content=images&vmid=%d", vm.Node, url.PathEscape(storage), vm.VMID), &content)
		if err != nil {
			return nil, fmt.Errorf("cannot list images on storage %s: %w", storage, err)
		}
		for _, item := range content {
			if item.VMID == uint64(vm.VMID) && volumes.Has(item.Volid) {
				images = append(images, item.Volid)
			}
		}
	}
	return images, nil
}

// removeImages starts the removal of all images, waits for the tasks and
// returns the failures by volume ID.
func (c *APIClient) removeImages(ctx context.Context, node string, images []string) map[string]error {
	failures := map[string]error{}
	tasks := map[string]string{}
	for _, volid := range images {
		var upid proxmox.UPID
		err := c.Delete(ctx, fmt.Sprintf("/nodes/%s/storage/%s/content/%s", node, url.PathEscape(volumeStorage(volid)), volumePath(volid)), &upid)
		if err != nil {
			failures[volid] = err
		} else if upid != "" {
			tasks[volid] = string(upid)
		}
	}

	for {
		for volid, upid := range tasks {
			done, err := c.imageRemovalDone(ctx, upid)
			if !done {
				continue
			}
			delete(tasks, volid)
			if err != nil {
				failures[volid] = err
			}
		}
		if len(tasks) == 0 {
			return failures
		}

		select {
		case <-ctx.Done():
			for volid := range tasks {
				failures[volid] = errTaskRunning
			}
			return failures
		case <-time.After(imageRemovalPollInterval):
		}
	}
}

// imageRemovalDone reports whether the task has ended, and its failure.
func (c *APIClient) imageRemovalDone(ctx context.Context, upid string) (bool, error) {
	task, err := c.GetTask(ctx, upid)
	if err != nil {
		return !noAnswer(err), err
	}
	if task.Status == proxmox.TaskRunning {
		return false, nil
	}
	if task.ExitStatus == "OK" || strings.HasPrefix(task.ExitStatus, "WARNINGS") {
		return true, nil
	}
	return true, fmt.Errorf("task %s: %s", upid, task.ExitStatus)
}

// retryReason returns why another attempt can succeed after err, or nil if
// neither err nor any error joined in it is gone on another attempt.
func retryReason(err error) error {
	msg := err.Error()
	switch {
	// The lock of a shared storage and of a local storage, respectively.
	case strings.Contains(msg, "got lock request timeout"),
		strings.Contains(msg, "can't lock file") && strings.Contains(msg, "got timeout"):
		return errStorageLocked
	case errors.Is(err, errTaskRunning):
		return errTaskRunning
	case noAnswer(err):
		return errNoAnswer
	case errors.Is(err, errImageStillListed):
		return errImageStillListed
	}
	return nil
}

// noAnswer reports whether the Proxmox node did not answer a request completely.
// go-proxmox drops the status code of any answer that is not JSON, such as the
// 595 to 597 of pveproxy, so other errors of a proxy are included as well.
func noAnswer(err error) bool {
	var netErr net.Error // includes url.Error and context.DeadlineExceeded
	var syntaxErr *json.SyntaxError
	return errors.As(err, &netErr) || errors.As(err, &syntaxErr) || errors.Is(err, io.ErrUnexpectedEOF)
}

// volumePath escapes a volume ID for a URL. Slashes are kept, because Proxmox
// accepts them and some proxies reject escaped ones.
func volumePath(volid string) string {
	return strings.ReplaceAll(url.PathEscape(volid), "%2F", "/")
}

func volumeStorage(volid string) string {
	storage, _, _ := strings.Cut(volid, ":")
	return storage
}
