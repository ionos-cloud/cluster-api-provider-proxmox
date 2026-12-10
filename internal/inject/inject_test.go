/*
Copyright 2024-2026 IONOS Cloud.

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

package inject

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"testing"

	"github.com/go-logr/logr"
	"github.com/jarcoal/httpmock"
	"github.com/luthermonson/go-proxmox"
	"github.com/stretchr/testify/require"

	"github.com/ionos-cloud/cluster-api-provider-proxmox/pkg/cloudinit"
	"github.com/ionos-cloud/cluster-api-provider-proxmox/pkg/ignition"
	"github.com/ionos-cloud/cluster-api-provider-proxmox/pkg/network"
	"github.com/ionos-cloud/cluster-api-provider-proxmox/pkg/proxmox/goproxmox"
)

const (
	baseURLWithTrailingSlash = "http://pve.local.test/"
	bootstrapData            = `{
  "ignition": {
    "config": {},
    "security": {
      "tls": {}
    },
    "timeouts": {},
    "version": "2.3.0"
  },
  "networkd": {},
  "passwd": {
    "users": [
      {
        "name": "core",
        "sshAuthorizedKeys": [
          "ssh-ed25519 ..."
        ]
      }
    ]
  },
  "storage": {
    "files": [
      {
        "filesystem": "root",
        "path": "/etc/sudoers.d/core",
        "contents": {
          "source": "data:,core%20ALL%3D(ALL)%20NOPASSWD%3AALL%0A",
          "verification": {}
        },
        "mode": 384
      }
    ]
  },
  "systemd": {
    "units": [
      {
        "contents": "[Unit]\nDescription=kubeadm\n# Run only once. After successful run, this file is moved to /tmp/.\nConditionPathExists=/etc/kubeadm.yml\nAfter=network.target\n[Service]\n# To not restart the unit when it exits, as it is expected.\nType=oneshot\nExecStart=/etc/kubeadm.sh\n[Install]\nWantedBy=multi-user.target\n",
        "enabled": true,
        "name": "kubeadm.service"
      }
    ]
  }
}`
)

func TestISOInjectorInjectCloudInit(t *testing.T) {
	client := newTestClient(t)

	vm := &proxmox.VirtualMachine{
		Node: "pve",
		VMID: proxmox.StringOrUint64(100),
		VirtualMachineConfig: &proxmox.VirtualMachineConfig{
			Agent:     "1",
			TagsSlice: []string{"my-vm"},
			Tags:      "my-vm",
		},
	}

	httpmock.RegisterResponder(http.MethodGet, fmt.Sprintf(`=~/nodes/%s/status`, "pve"),
		newJSONResponder(200, proxmox.Node{Name: "pve"}, 2))

	httpmock.RegisterResponder(http.MethodGet, fmt.Sprintf(`=~/nodes/%s/qemu/%d/status/current`, "pve", 100),
		newJSONResponder(200, vm, 1))

	httpmock.RegisterResponder(http.MethodGet, fmt.Sprintf(`=~/nodes/%s/qemu/%d/config`, "pve", 100),
		newJSONResponder(200, vm.VirtualMachineConfig, 1))

	vm, err := client.GetVM(context.Background(), "pve", 100)
	require.NoError(t, err)

	injector := &ISOInjector{
		VirtualMachine: vm,
		BootstrapData:  []byte(""),
		MetaRenderer:   cloudinit.NewMetadata("xxx-xxxx", "my-custom-vm", "1.2.3", true),
		NetworkRenderer: cloudinit.NewNetworkConfig([]network.ConfigData{
			{
				Type:       "ethernet",
				Name:       "eth0",
				MacAddress: "aa:bb:cc:dd:ee:ff",
				IPConfigs:  []network.IPConfig{{IPAddress: netip.MustParsePrefix("10.1.1.6/24")}},
				DNSServers: []string{"8.8.8.8", "8.8.4.4"},
				Routes:     []network.RoutingData{{To: netip.MustParsePrefix("0.0.0.0/0")}},
			},
		}),
	}

	httpmock.RegisterResponder(http.MethodGet, fmt.Sprintf(`=~/nodes/%s/storage`, "pve"),
		newJSONResponder(200, &proxmox.Storages{{Name: "iso", Content: "iso", Enabled: 1}}, 1))

	ptask := &proxmox.Task{
		UPID:      "UPID:pve:003B4235:1DF4ABCA:667C1C45:vncproxy:103:root@pam:",
		Type:      "upload",
		User:      "foo",
		Status:    "completed",
		Node:      "pve",
		IsRunning: false,
	}

	httpmock.RegisterResponder(http.MethodPost, fmt.Sprintf(`=~/nodes/%s/storage/iso/upload`, "pve"),
		newJSONResponder(200, ptask.UPID, 1))

	httpmock.RegisterResponder(http.MethodGet, fmt.Sprintf(`=~/nodes/%s/tasks/%s/status`, "pve", string(ptask.UPID)),
		newJSONResponder(200, ptask, 4))

	httpmock.RegisterResponder(http.MethodPost, fmt.Sprintf(`=~/nodes/%s/qemu/%d/config`, "pve", 100),
		newJSONResponder(200, ptask.UPID, 2))

	err = injector.Inject(context.Background(), "cloud-config")
	require.NoError(t, err)
}

func TestISOInjectorInjectCloudInit_Errors(t *testing.T) {
	vm := &proxmox.VirtualMachine{
		Node: "pve",
		VMID: proxmox.StringOrUint64(100),
	}
	injector := &ISOInjector{
		VirtualMachine: vm,
		BootstrapData:  []byte(""),
		MetaRenderer:   cloudinit.NewMetadata("xxx-xxxx", "", "", true),
		NetworkRenderer: cloudinit.NewNetworkConfig([]network.ConfigData{
			{
				Type:       "ethernet",
				Name:       "eth0",
				MacAddress: "aa:bb:cc:dd:ee:ff",
				IPConfigs:  []network.IPConfig{{IPAddress: netip.MustParsePrefix("10.1.1.6/24")}},
				DNSServers: []string{"8.8.8.8", "8.8.4.4"},
				Routes: []network.RoutingData{{
					To:  netip.MustParsePrefix("0.0.0.0/0"),
					Via: netip.MustParseAddr("10.1.1.1"),
				}},
			},
		}),
	}

	// missing hostname
	err := injector.Inject(context.Background(), "cloud-config")
	require.Error(t, err)

	// missing network
	injector.MetaRenderer = cloudinit.NewMetadata("xxx-xxxx", "my-custom-vm", "1.2.3", false)
	injector.NetworkRenderer = cloudinit.NewNetworkConfig(nil)
	err = injector.Inject(context.Background(), "cloudinit")
	require.Error(t, err)
}

func TestISOInjectorInject_ISOError(t *testing.T) {
	client := newTestClient(t)

	vm := &proxmox.VirtualMachine{
		Node:                 "pve",
		VMID:                 proxmox.StringOrUint64(100),
		VirtualMachineConfig: &proxmox.VirtualMachineConfig{},
	}

	httpmock.RegisterResponder(http.MethodGet, fmt.Sprintf(`=~/nodes/%s/status`, "pve"),
		newJSONResponder(200, proxmox.Node{Name: "pve"}, 3))

	httpmock.RegisterResponder(http.MethodGet, fmt.Sprintf(`=~/nodes/%s/qemu/%d/status/current`, "pve", 100),
		newJSONResponder(200, vm, 1))

	httpmock.RegisterResponder(http.MethodGet, fmt.Sprintf(`=~/nodes/%s/qemu/%d/config`, "pve", 100),
		newJSONResponder(200, vm.VirtualMachineConfig, 1))

	vm, err := client.GetVM(context.Background(), "pve", 100)
	require.NoError(t, err)

	injector := &ISOInjector{
		VirtualMachine: vm,
		BootstrapData:  []byte(""),
		MetaRenderer:   cloudinit.NewMetadata("xxx-xxxx", "my-custom-vm", "1.2.3", true),
		NetworkRenderer: cloudinit.NewNetworkConfig([]network.ConfigData{
			{
				Type:       "ethernet",
				Name:       "eth0",
				MacAddress: "aa:bb:cc:dd:ee:ff",
				IPConfigs:  []network.IPConfig{{IPAddress: netip.MustParsePrefix("10.1.1.6/24")}},
				DNSServers: []string{"8.8.8.8", "8.8.4.4"},
				Routes:     []network.RoutingData{{To: netip.MustParsePrefix("0.0.0.0/0")}},
			},
		}),
		IgnitionEnricher: &ignition.Enricher{
			BootstrapData: []byte(bootstrapData),
			Hostname:      "my-custom-vm",
			InstanceID:    "xxxx-xxx",
			ProviderID:    "proxmox://xxxx-xxx",
			Network: []network.ConfigData{
				{
					Name:       "eth0",
					IPConfigs:  []network.IPConfig{{IPAddress: netip.MustParsePrefix("10.1.1.6/24")}},
					DNSServers: []string{"8.8.8.8", "8.8.4.4"},
					Routes: []network.RoutingData{{
						To:  netip.MustParsePrefix("0.0.0.0/0"),
						Via: netip.MustParseAddr("10.1.1.1"),
					}},
				},
			},
		},
	}

	httpmock.RegisterResponder(http.MethodGet, fmt.Sprintf(`=~/nodes/%s/storage`, "pve"),
		newJSONResponder(200, &proxmox.Storages{{Name: "iso", Content: "iso", Enabled: 1}}, 2))

	httpmock.RegisterResponder(http.MethodPost, fmt.Sprintf(`=~/nodes/%s/storage/iso/upload`, "pve"),
		httpmock.NewStringResponder(http.StatusInternalServerError, ""))

	for _, format := range []BootstrapDataFormat{CloudConfigFormat, IgnitionFormat} {
		err = injector.Inject(context.Background(), format)
		require.ErrorAs(t, err, &ISOError{}, format)
		require.ErrorContains(t, err, "unable to inject", format)
		require.Error(t, errors.Unwrap(err), format)
	}
}

func TestISOInjectorInjectIgnition(t *testing.T) {
	client := newTestClient(t)

	vm := &proxmox.VirtualMachine{
		Node: "pve",
		VMID: proxmox.StringOrUint64(100),
		VirtualMachineConfig: &proxmox.VirtualMachineConfig{
			Agent:     "1",
			TagsSlice: []string{"flatcar"},
			Tags:      "flatcar",
		},
	}

	httpmock.RegisterResponder(http.MethodGet, fmt.Sprintf(`=~/nodes/%s/status`, "pve"),
		newJSONResponder(200, proxmox.Node{Name: "pve"}, 2))

	httpmock.RegisterResponder(http.MethodGet, fmt.Sprintf(`=~/nodes/%s/qemu/%d/status/current`, "pve", 100),
		newJSONResponder(200, vm, 1))

	httpmock.RegisterResponder(http.MethodGet, fmt.Sprintf(`=~/nodes/%s/qemu/%d/config`, "pve", 100),
		newJSONResponder(200, vm.VirtualMachineConfig, 1))

	vm, err := client.GetVM(context.Background(), "pve", 100)
	require.NoError(t, err)

	enricher := &ignition.Enricher{
		BootstrapData: []byte(bootstrapData),
		Hostname:      "my-custom-vm",
		InstanceID:    "xxxx-xxx",
		ProviderID:    "proxmox://xxxx-xxx",
		Network: []network.ConfigData{
			{
				Name:       "eth0",
				IPConfigs:  []network.IPConfig{{IPAddress: netip.MustParsePrefix("10.1.1.6/24")}},
				DNSServers: []string{"8.8.8.8", "8.8.4.4"},
				Routes: []network.RoutingData{{
					To:  netip.MustParsePrefix("0.0.0.0/0"),
					Via: netip.MustParseAddr("10.1.1.1"),
				}},
			},
		},
	}

	injector := &ISOInjector{
		VirtualMachine:   vm,
		BootstrapData:    []byte(bootstrapData),
		MetaRenderer:     cloudinit.NewMetadata("xxx-xxxx", "my-custom-vm", "1.2.3", false),
		IgnitionEnricher: enricher,
	}

	httpmock.RegisterResponder(http.MethodGet, fmt.Sprintf(`=~/nodes/%s/storage`, "pve"),
		newJSONResponder(200, &proxmox.Storages{{Name: "iso", Content: "iso", Enabled: 1}}, 1))

	ptask := &proxmox.Task{
		UPID:      "UPID:pve:003B4235:1DF4ABCA:667C1C45:vncproxy:103:root@pam:",
		Type:      "upload",
		User:      "foo",
		Status:    "completed",
		Node:      "pve",
		IsRunning: false,
	}

	httpmock.RegisterResponder(http.MethodPost, fmt.Sprintf(`=~/nodes/%s/storage/iso/upload`, "pve"),
		newJSONResponder(200, ptask.UPID, 1))

	httpmock.RegisterResponder(http.MethodGet, fmt.Sprintf(`=~/nodes/%s/tasks/%s/status`, "pve", string(ptask.UPID)),
		newJSONResponder(200, ptask, 4))

	httpmock.RegisterResponder(http.MethodPost, fmt.Sprintf(`=~/nodes/%s/qemu/%d/config`, "pve", 100),
		newJSONResponder(200, ptask.UPID, 2))

	err = injector.Inject(context.Background(), "ignition")
	require.NoError(t, err)
}

func TestISOInjectorInjectIgnition_Errors(t *testing.T) {
	vm := &proxmox.VirtualMachine{
		Node: "pve",
		VMID: proxmox.StringOrUint64(100),
	}
	e := &ignition.Enricher{
		BootstrapData: []byte(bootstrapData),
		Hostname:      "my-custom-vm",
		InstanceID:    "xxxx-xxx",
		ProviderID:    "proxmox://xxxx-xxx",
		Network: []network.ConfigData{
			{
				Name:       "eth0",
				IPConfigs:  []network.IPConfig{{IPAddress: netip.MustParsePrefix("10.1.1.9/24")}},
				DNSServers: []string{"10.1.1.1"},
				Routes: []network.RoutingData{{
					To:  netip.MustParsePrefix("0.0.0.0/0"),
					Via: netip.MustParseAddr("10.1.1.1"),
				}},
			},
		},
	}
	injector := &ISOInjector{
		VirtualMachine:   vm,
		MetaRenderer:     nil,
		IgnitionEnricher: e,
	}

	// missing metadata renderer
	e.BootstrapData = []byte(bootstrapData)
	err := injector.Inject(context.Background(), "ignition")
	require.Error(t, err)

	// missing hostname
	injector.MetaRenderer = cloudinit.NewMetadata("xxxx-xxxxx", "", "1.2.3", false)
	e.BootstrapData = []byte(bootstrapData)
	err = injector.Inject(context.Background(), "ignition")
	require.Error(t, err)

	// no bootstrapdata
	e.BootstrapData = nil
	injector.MetaRenderer = cloudinit.NewMetadata("xxxx-xxxxx", "my-custom-vm", "1.2.3", true)
	injector.BootstrapData = []byte("invalid")
	err = injector.Inject(context.Background(), "ignition")
	require.Error(t, err)

	// no enricher
	injector.IgnitionEnricher = nil
	err = injector.Inject(context.Background(), "ignition")
	require.Error(t, err, "ignition enricher is not defined")

	// enrich failed - invalid ignition
	e.BootstrapData = []byte("invalid")
	injector.IgnitionEnricher = e
	err = injector.Inject(context.Background(), "ignition")
	require.Error(t, err, "unable to enrich ignition")
}

func TestISOInjectorInject_Unsupported(t *testing.T) {
	vm := &proxmox.VirtualMachine{
		Node: "pve",
		VMID: proxmox.StringOrUint64(100),
	}
	injector := &ISOInjector{
		VirtualMachine: vm,
		BootstrapData:  []byte(""),
		MetaRenderer:   cloudinit.NewMetadata("xxx-xxxx", "", "1.2.3", false),
		NetworkRenderer: cloudinit.NewNetworkConfig([]network.ConfigData{
			{
				Type:       "ethernet",
				Name:       "eth0",
				MacAddress: "aa:bb:cc:dd:ee:ff",
				IPConfigs:  []network.IPConfig{{IPAddress: netip.MustParsePrefix("10.1.1.6/24")}},
				DNSServers: []string{"8.8.8.8", "8.8.4.4"},
				Routes: []network.RoutingData{{
					To:  netip.MustParsePrefix("0.0.0.0/0"),
					Via: netip.MustParseAddr("10.1.1.1"),
				}},
			},
		}),
	}

	// unsupported format
	err := injector.Inject(context.Background(), "invalid")
	require.Error(t, err)
}

// TestISOInjectorInject_Storage checks which storage the ISO is uploaded to when a node has
// more than one storage allowing ISO content.
func TestISOInjectorInject_Storage(t *testing.T) {
	const (
		apiURL      = baseURLWithTrailingSlash + "api2/json/nodes/pve/"
		disksUpload = "POST " + apiURL + "storage/disks/upload"
		isoUpload   = "POST " + apiURL + "storage/capi-iso/upload"
	)

	tests := []struct {
		name         string
		storage      string
		format       BootstrapDataFormat
		wantUpload   string
		wantNoUpload string
		wantISOError bool
	}{
		{name: "cloud-init pinned", storage: "capi-iso", format: CloudConfigFormat, wantUpload: isoUpload, wantNoUpload: disksUpload},
		{name: "ignition pinned", storage: "capi-iso", format: IgnitionFormat, wantUpload: isoUpload, wantNoUpload: disksUpload},
		{name: "not pinned", format: CloudConfigFormat, wantUpload: disksUpload, wantNoUpload: isoUpload, wantISOError: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := newTestClient(t)

			vm := &proxmox.VirtualMachine{
				Node:                 "pve",
				VMID:                 proxmox.StringOrUint64(100),
				VirtualMachineConfig: &proxmox.VirtualMachineConfig{},
			}
			ptask := &proxmox.Task{UPID: "UPID:pve:003B4235:1DF4ABCA:667C1C45:vncproxy:103:root@pam:", Status: "completed", Node: "pve"}

			httpmock.RegisterResponder(http.MethodGet, apiURL+"status", newJSONResponder(200, proxmox.Node{Name: "pve"}, 10))
			httpmock.RegisterResponder(http.MethodGet, apiURL+"qemu/100/status/current", newJSONResponder(200, vm, 1))
			httpmock.RegisterResponder(http.MethodGet, apiURL+"qemu/100/config", newJSONResponder(200, vm.VirtualMachineConfig, 1))
			// The disk storage also allows ISO content and sorts first, like the workload storage of a cluster.
			httpmock.RegisterResponder(http.MethodGet, apiURL+"storage", newJSONResponder(200, &proxmox.Storages{
				{Name: "disks", Content: "images,iso", Enabled: 1},
				{Name: "capi-iso", Content: "iso", Enabled: 1},
			}, 10))
			httpmock.RegisterResponder(http.MethodGet, apiURL+"storage/capi-iso/status",
				newJSONResponder(200, &proxmox.Storage{Name: "capi-iso", Content: "iso", Enabled: 1}, 10))
			// The Proxmox VE user may only upload to capi-iso.
			httpmock.RegisterResponder(http.MethodPost, apiURL+"storage/disks/upload", httpmock.NewStringResponder(http.StatusForbidden, ""))
			httpmock.RegisterResponder(http.MethodPost, apiURL+"storage/capi-iso/upload", newJSONResponder(200, ptask.UPID, 10))
			httpmock.RegisterResponder(http.MethodGet, `=~/nodes/pve/tasks/.*/status`, newJSONResponder(200, ptask, 10))
			httpmock.RegisterResponder(http.MethodPost, apiURL+"qemu/100/config", newJSONResponder(200, ptask.UPID, 10))

			vm, err := client.GetVM(context.Background(), "pve", 100)
			require.NoError(t, err)

			nics := []network.ConfigData{{
				Type:       "ethernet",
				Name:       "eth0",
				MacAddress: "aa:bb:cc:dd:ee:ff",
				IPConfigs:  []network.IPConfig{{IPAddress: netip.MustParsePrefix("10.1.1.6/24")}},
				DNSServers: []string{"8.8.8.8"},
				Routes:     []network.RoutingData{{To: netip.MustParsePrefix("0.0.0.0/0"), Via: netip.MustParseAddr("10.1.1.1")}},
			}}
			injector := &ISOInjector{
				VirtualMachine:  vm,
				BootstrapData:   []byte(bootstrapData),
				MetaRenderer:    cloudinit.NewMetadata("xxx-xxxx", "my-custom-vm", "1.2.3", true),
				NetworkRenderer: cloudinit.NewNetworkConfig(nics),
				Storage:         tt.storage,
				IgnitionEnricher: &ignition.Enricher{
					BootstrapData: []byte(bootstrapData),
					Hostname:      "my-custom-vm",
					InstanceID:    "xxxx-xxx",
					ProviderID:    "proxmox://xxxx-xxx",
					Network:       nics,
				},
			}

			err = injector.Inject(context.Background(), tt.format)
			if tt.wantISOError {
				require.ErrorAs(t, err, &ISOError{})
			} else {
				require.NoError(t, err)
			}

			calls := httpmock.GetCallCountInfo()
			require.Equal(t, 1, calls[tt.wantUpload])
			require.Zero(t, calls[tt.wantNoUpload])
		})
	}
}

// TestISOInjectorInject_NoISOStorage checks the hint when no storage on the node allows ISO content.
func TestISOInjectorInject_NoISOStorage(t *testing.T) {
	const apiURL = baseURLWithTrailingSlash + "api2/json/nodes/pve/"

	client := newTestClient(t)

	vm := &proxmox.VirtualMachine{
		Node:                 "pve",
		VMID:                 proxmox.StringOrUint64(100),
		VirtualMachineConfig: &proxmox.VirtualMachineConfig{},
	}

	httpmock.RegisterResponder(http.MethodGet, apiURL+"status", newJSONResponder(200, proxmox.Node{Name: "pve"}, 10))
	httpmock.RegisterResponder(http.MethodGet, apiURL+"qemu/100/status/current", newJSONResponder(200, vm, 1))
	httpmock.RegisterResponder(http.MethodGet, apiURL+"qemu/100/config", newJSONResponder(200, vm.VirtualMachineConfig, 1))
	httpmock.RegisterResponder(http.MethodGet, apiURL+"storage", newJSONResponder(200, &proxmox.Storages{
		{Name: "disks", Content: "images", Enabled: 1},
	}, 10))

	vm, err := client.GetVM(context.Background(), "pve", 100)
	require.NoError(t, err)

	injector := &ISOInjector{
		VirtualMachine: vm,
		BootstrapData:  []byte(bootstrapData),
		MetaRenderer:   cloudinit.NewMetadata("xxx-xxxx", "my-custom-vm", "1.2.3", true),
		NetworkRenderer: cloudinit.NewNetworkConfig([]network.ConfigData{{
			Type:       "ethernet",
			Name:       "eth0",
			MacAddress: "aa:bb:cc:dd:ee:ff",
			IPConfigs:  []network.IPConfig{{IPAddress: netip.MustParsePrefix("10.1.1.6/24")}},
			DNSServers: []string{"8.8.8.8"},
			Routes:     []network.RoutingData{{To: netip.MustParsePrefix("0.0.0.0/0"), Via: netip.MustParseAddr("10.1.1.1")}},
		}}),
	}

	err = injector.Inject(context.Background(), CloudConfigFormat)
	require.ErrorAs(t, err, &ISOError{})
	require.ErrorIs(t, err, proxmox.ErrNotFound)
	require.ErrorContains(t, err, "set cloudInitStorage")
}

func newTestClient(t *testing.T) *goproxmox.APIClient {
	httpmock.Activate()
	t.Cleanup(httpmock.DeactivateAndReset)

	httpmock.RegisterResponder(http.MethodGet, baseURLWithTrailingSlash+"api2/json/version",
		newJSONResponder(200, proxmox.Version{Release: "test"}, 1))

	client, err := goproxmox.NewAPIClient(context.Background(), logr.Discard(), baseURLWithTrailingSlash)
	require.NoError(t, err)

	return client
}

func newJSONResponder(status int, data any, times int) httpmock.Responder {
	return httpmock.NewJsonResponderOrPanic(status, map[string]any{"data": data}).Times(times)
}
