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

package v1alpha1

import (
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/utils/ptr"

	"github.com/ionos-cloud/cluster-api-provider-proxmox/api/v1alpha2"
)

// firewallOf returns the firewall setting of the named device in spec.
func firewallOf(t *testing.T, spec v1alpha2.ProxmoxMachineSpec, name string) *bool {
	t.Helper()
	require.NotNil(t, spec.Network)
	i := getNetByName(spec.Network.NetworkDevices, name)
	require.GreaterOrEqual(t, i, 0, "device %s is missing", name)
	return spec.Network.NetworkDevices[i].Firewall
}

func reorderedFirewallSpec() v1alpha2.ProxmoxMachineSpec {
	return v1alpha2.ProxmoxMachineSpec{
		Network: &v1alpha2.NetworkSpec{
			// net1 comes first: v1alpha1 rebuilds net0 first, so restoring by
			// index would swap the two settings.
			NetworkDevices: []v1alpha2.NetworkDevice{
				{Name: "net1", Bridge: ptr.To("vmbr1"), Model: ptr.To("virtio"), Firewall: ptr.To(true)},
				{Name: "net0", Bridge: ptr.To("vmbr0"), Model: ptr.To("virtio"), Firewall: ptr.To(false)},
			},
		},
	}
}

func TestFirewallRoundTripReorderedDevices(t *testing.T) {
	hub := &v1alpha2.ProxmoxMachine{Spec: reorderedFirewallSpec()}

	spoke := &ProxmoxMachine{}
	require.NoError(t, spoke.ConvertFrom(hub))
	back := &v1alpha2.ProxmoxMachine{}
	require.NoError(t, spoke.ConvertTo(back))

	require.Equal(t, ptr.To(true), firewallOf(t, back.Spec, "net1"))
	require.Equal(t, ptr.To(false), firewallOf(t, back.Spec, "net0"))
}

func TestFirewallRoundTripReorderedDevicesTemplate(t *testing.T) {
	hub := &v1alpha2.ProxmoxMachineTemplate{}
	hub.Spec.Template.Spec = reorderedFirewallSpec()

	spoke := &ProxmoxMachineTemplate{}
	require.NoError(t, spoke.ConvertFrom(hub))
	back := &v1alpha2.ProxmoxMachineTemplate{}
	require.NoError(t, spoke.ConvertTo(back))

	require.Equal(t, ptr.To(true), firewallOf(t, back.Spec.Template.Spec, "net1"))
	require.Equal(t, ptr.To(false), firewallOf(t, back.Spec.Template.Spec, "net0"))
}
