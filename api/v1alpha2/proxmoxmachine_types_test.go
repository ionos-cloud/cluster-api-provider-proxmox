/*
Copyright 2023-2026 IONOS Cloud.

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

package v1alpha2

import (
	"context"
	"strconv"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	. "github.com/ionos-cloud/cluster-api-provider-proxmox/pkg/consts"
)

func defaultMachine() *ProxmoxMachine {
	return &ProxmoxMachine{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-machine",
			Namespace: metav1.NamespaceDefault,
		},
		Spec: ProxmoxMachineSpec{
			ProviderID:       "proxmox://a1b2c3d4-e5f6-7890-abcd-ef1234567890",
			VirtualMachineID: new(int64(100)),
			VirtualMachineCloneSpec: VirtualMachineCloneSpec{
				TemplateSource: TemplateSource{
					SourceNode: new("pve1"),
					TemplateID: new(int32(100)),
				},
			},
			Disks: &Storage{
				BootVolume: &DiskSize{
					Disk:   "scsi0",
					SizeGB: 100,
				},
			},
			Network: &NetworkSpec{
				NetworkDevices: []NetworkDevice{{
					Name: DefaultNetworkDevice,
				}},
			},
		},
	}
}

var _ = Describe("ProxmoxMachine Test", func() {
	AfterEach(func() {
		err := k8sClient.Delete(context.Background(), defaultMachine())
		Expect(client.IgnoreNotFound(err)).To(Succeed())
	})

	Context("VirtualMachineCloneSpec", func() {
		It("Should not allow specifying format if full clone is disabled", func() {
			dm := defaultMachine()
			dm.Spec.Format = new(TargetStorageFormatRaw)
			dm.Spec.Full = new(false)

			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("Must set full=true when specifying format")))
		})

		It("Should not allow specifying storage if full clone is disabled", func() {
			dm := defaultMachine()
			dm.Spec.Storage = new("local")
			dm.Spec.Full = new(false)

			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("Must set full=true when specifying storage")))
		})

		It("Should allow disabling full clone in absence of format and storage", func() {
			dm := defaultMachine()
			dm.Spec.Format = nil
			dm.Spec.Storage = nil
			dm.Spec.Full = new(false)

			Expect(k8sClient.Create(context.Background(), dm)).Should(Succeed())
		})

		It("Should disallow absence of SourceNode, TemplateID, and TemplateSelector", func() {
			dm := defaultMachine()
			dm.Spec.TemplateSource.SourceNode = nil
			dm.Spec.TemplateSource.TemplateID = nil
			dm.Spec.TemplateSelector = nil
			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("must define either a SourceNode with a TemplateID or a TemplateSelector")))
		})

		It("Should not allow specifying TemplateSelector together with SourceNode and/or TemplateID", func() {
			dm := defaultMachine()
			dm.Spec.TemplateSelector = &TemplateSelector{MatchTags: []string{"test"}}
			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("must define either a SourceNode with a TemplateID or a TemplateSelector")))
		})

		It("Should not allow specifying TemplateSelector with empty MatchTags", func() {
			dm := defaultMachine()
			dm.Spec.TemplateSelector = &TemplateSelector{MatchTags: []string{}}

			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("spec.templateSelector.matchTags: Required value")))
		})

		It("Should only allow valid MatchTags", func() {
			testCases := []struct {
				tag          string
				expectErrror bool
				errorMessage string
			}{
				// Valid Tags
				{"valid_tag", false, ""},
				{"Valid-Tag", false, ""},
				{"valid.tag", false, ""},
				{"VALID+TAG", false, ""},
				{"123tag", false, ""},
				{"tag123", false, ""},
				{"tag_with-hyphen", false, ""},
				{"tag.with.plus+_and-hyphen", false, ""},
				{"_tag_with_underscore", false, ""},

				// Invalid Tags
				{"", true, "in body should match"},         // Empty string
				{"-invalid", true, "in body should match"}, // Starts with a hyphen
				{"+invalid", true, "in body should match"}, // Starts with a plus
				{".invalid", true, "in body should match"}, // Starts with a dot
				{" invalid", true, "in body should match"}, // Starts with a space
				{"invalid!", true, "in body should match"}, // Contains an exclamation mark
				{"invalid@", true, "in body should match"}, // Contains an at symbol
				{"invalid#", true, "in body should match"}, // Contains a hash symbol
				{"inval id", true, "in body should match"}, // Contains a whitespace
			}

			// Iterate through each test case
			for i, testCase := range testCases {
				// Create a new ProxmoxMachine object for each test case
				dm := defaultMachine()

				// Set the name of the machine to a unique value based on the test case index
				dm.ObjectMeta.Name = "test-machine-" + strconv.Itoa(i)

				// Set the template selector to match the tag from the test case
				dm.Spec.TemplateSource.SourceNode = nil
				dm.Spec.TemplateSource.TemplateID = nil
				dm.Spec.TemplateSelector = &TemplateSelector{MatchTags: []string{testCase.tag}}

				// Run test
				if !testCase.expectErrror {
					Expect(k8sClient.Create(context.Background(), dm)).To(Succeed())
				} else {
					Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring(testCase.errorMessage)))
				}
			}
		})
	})

	Context("ProviderID", func() {
		It("Should reject invalid providerID", func() {
			dm := defaultMachine()
			dm.Spec.ProviderID = "proxmox://not-a-uuid"
			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("spec.providerID in body should be at least 46 chars long")))
		})

		It("Should reject invalid providerID UUID", func() {
			dm := defaultMachine()
			dm.Spec.ProviderID = "proxmox://a1b2c3d4ae5f6b7890cabcddef1234567890"
			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("spec.providerID in body should match")))
		})

		It("Should reject providerID without proxmox:// prefix", func() {
			dm := defaultMachine()
			dm.Spec.ProviderID = "a1b2c3d4-e5f6-7890-abcd-ef1234567890"
			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("spec.providerID in body should be at least 46 chars long")))
		})
	})

	Context("Disks", func() {
		It("Should not allow updates to disks", func() {
			dm := defaultMachine()
			Expect(k8sClient.Create(context.Background(), dm)).To(Succeed())
			dm.Spec.Disks.BootVolume.SizeGB = 50
			Expect(k8sClient.Update(context.Background(), dm)).Should(MatchError(ContainSubstring("is immutable")))
		})

		It("Should not allow negative or less than minimum values", func() {
			dm := defaultMachine()

			dm.Spec.Disks.BootVolume.SizeGB = -10
			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("greater than or equal to 5")))

			dm.Spec.Disks.BootVolume.SizeGB = 4
			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("greater than or equal to 5")))
		})
	})

	Context("Network", func() {
		It("Should set default bridge", func() {
			dm := defaultMachine()
			dm.Spec.Network = &NetworkSpec{
				NetworkDevices: []NetworkDevice{{
					Bridge: new(""),
				}},
			}

			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("should be at least 1 chars long")))
		})

		It("Should not allow non-proxmox network name", func() {
			dm := defaultMachine()
			dm.Spec.Network = &NetworkSpec{
				NetworkDevices: []NetworkDevice{{
					Name:   "asdf",
					Bridge: new("vmbr0"),
				}},
			}

			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("spec.network.networkDevices[0].name: Invalid value: \"asdf\":")))
		})

		It("Should not allow net0 in additional network devices", func() {
			dm := defaultMachine()
			dm.Spec.Network = &NetworkSpec{
				NetworkDevices: []NetworkDevice{{
					Bridge: new("vmbr0"),
				}, {
					Name: DefaultNetworkDevice,
					InterfaceConfig: InterfaceConfig{
						IPPoolRef: []corev1.TypedLocalObjectReference{{
							APIGroup: new("ipam.cluster.x-k8s.io"),
							Kind:     InClusterIPPool,
							Name:     "some-pool",
						}},
					},
				}},
			}

			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("spec.network.networkDevices[1]: Duplicate value")))
		})

		It("Should only allow IPAM pool resources in IPPoolRef apiGroup", func() {
			dm := defaultMachine()
			dm.Spec.Network = &NetworkSpec{
				NetworkDevices: []NetworkDevice{{
					Bridge: new("vmbr0"),
					Name:   "net1",
					InterfaceConfig: InterfaceConfig{
						IPPoolRef: []corev1.TypedLocalObjectReference{{
							APIGroup: new("apps"),
							Name:     "some-app",
						}},
					},
				}},
			}
			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("ipPoolRef allows only IPAM apiGroup ipam.cluster.x-k8s.io")))
		})

		It("Should only allow IPAM pool resources in IPPoolRef kind", func() {
			dm := defaultMachine()
			dm.Spec.Network = &NetworkSpec{
				NetworkDevices: []NetworkDevice{{
					Bridge: new("vmbr0"),
					Name:   "net1",
					InterfaceConfig: InterfaceConfig{
						IPPoolRef: []corev1.TypedLocalObjectReference{{
							APIGroup: new("ipam.cluster.x-k8s.io"),
							Kind:     "ConfigMap",
							Name:     "some-app",
						}},
					},
				}},
			}
			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("ipPoolRef allows either InClusterIPPool or GlobalInClusterIPPool")))
		})

		It("Should not allow machine with network device mtu less than 1", func() {
			dm := defaultMachine()
			dm.Spec.Network = &NetworkSpec{
				NetworkDevices: []NetworkDevice{{
					Bridge: new("vmbr0"),
					MTU:    new(int32(0)),
				}},
			}

			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("invalid MTU value")))
		})

		It("Should not allow machine with network device mtu greater than 65520", func() {
			dm := defaultMachine()
			dm.Spec.Network = &NetworkSpec{
				NetworkDevices: []NetworkDevice{{
					Bridge: new("vmbr0"),
					MTU:    new(int32(65521)),
				}},
			}

			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("invalid MTU value")))
		})

		It("Should only allow VRFS with a non kernel routing table ", func() {
			dm := defaultMachine()
			dm.Spec.Network = &NetworkSpec{
				NetworkDevices: []NetworkDevice{{}},
				VirtualNetworkDevices: VirtualNetworkDevices{
					VRFs: []VRFDevice{{
						Name:  "vrf-blue",
						Table: 254,
					}},
				},
			}

			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("Cowardly refusing to insert l3mdev rules into kernel tables")))
		})

		It("Should only allow non kernel FIB rule priority", func() {
			dm := defaultMachine()
			dm.Spec.Network = &NetworkSpec{
				NetworkDevices: []NetworkDevice{{}},
				VirtualNetworkDevices: VirtualNetworkDevices{
					VRFs: []VRFDevice{{
						Name:  "vrf-blue",
						Table: 100,
						Routing: Routing{
							RoutingPolicy: []RoutingPolicySpec{{
								Priority: new(int64(32766)),
							}},
						},
					}},
				},
			}

			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("Cowardly refusing to insert FIB rule matching kernel rules")))
		})

		It("Should allow routing table IDs and metrics above the int32 range up to the uint32 maximum", func() {
			for _, v := range []int64{2147483648, 4294967295} {
				dm := vrfRoutingMachine()
				vrf := &dm.Spec.Network.VRFs[0]
				vrf.Table = v
				vrf.Routes[0].Metric = new(v)
				vrf.Routes[0].Table = new(v)
				vrf.RoutingPolicy[0].Table = new(v)

				Expect(k8sClient.Create(context.Background(), dm)).To(Succeed(), "value %d", v)

				got := &ProxmoxMachine{}
				Expect(k8sClient.Get(context.Background(), client.ObjectKeyFromObject(dm), got)).To(Succeed())
				gotVRF := got.Spec.Network.VRFs[0]
				Expect(gotVRF.Table).To(Equal(v))
				Expect(gotVRF.Routes[0].Metric).To(HaveValue(Equal(v)))
				Expect(gotVRF.Routes[0].Table).To(HaveValue(Equal(v)))
				Expect(gotVRF.RoutingPolicy[0].Table).To(HaveValue(Equal(v)))

				Expect(k8sClient.Delete(context.Background(), dm)).To(Succeed())
			}
		})

		It("Should not allow routing table IDs and metrics outside the uint32 range", func() {
			fields := map[string]struct {
				set     func(*VRFDevice, int64)
				minimum string
			}{
				"vrfs[0].table": {
					set:     func(vrf *VRFDevice, v int64) { vrf.Table = v },
					minimum: "1",
				},
				"vrfs[0].routes[0].metric": {
					set:     func(vrf *VRFDevice, v int64) { vrf.Routes[0].Metric = new(v) },
					minimum: "0",
				},
				"vrfs[0].routes[0].table": {
					set:     func(vrf *VRFDevice, v int64) { vrf.Routes[0].Table = new(v) },
					minimum: "0",
				},
				"vrfs[0].routingPolicy[0].table": {
					set:     func(vrf *VRFDevice, v int64) { vrf.RoutingPolicy[0].Table = new(v) },
					minimum: "0",
				},
			}

			for path, field := range fields {
				dm := vrfRoutingMachine()
				field.set(&dm.Spec.Network.VRFs[0], -1)
				Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(And(
					ContainSubstring(path),
					ContainSubstring("should be greater than or equal to "+field.minimum),
				)), path)

				dm = vrfRoutingMachine()
				field.set(&dm.Spec.Network.VRFs[0], 4294967296)
				Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(And(
					ContainSubstring(path),
					ContainSubstring("should be less than or equal to 4294967295"),
				)), path)
			}
		})

		It("Should not allow machine with network device vlan equal to 0", func() {
			dm := defaultMachine()
			dm.Spec.Network = &NetworkSpec{
				NetworkDevices: []NetworkDevice{{
					Bridge: new("vmbr0"),
					VLAN:   new(int32(0)),
				}},
			}

			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("should be greater than or equal to 1")))
		})

		It("Should not allow machine with network device vlan greater than 4094", func() {
			dm := defaultMachine()
			dm.Spec.Network = &NetworkSpec{
				NetworkDevices: []NetworkDevice{{
					Bridge: new("vmbr0"),
					VLAN:   new(int32(4095)),
				}},
			}

			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("should be less than or equal to 4094")))
		})
	})

	Context("Queues", func() {
		It("Should not allow machine with network device queue equal to 0", func() {
			dm := defaultMachine()
			dm.Spec.Network = &NetworkSpec{
				NetworkDevices: []NetworkDevice{{
					Bridge: new("vmbr0"),
					Queues: new(int32(0)),
				}},
			}

			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("should be greater than or equal to 1")))
		})

		It("Should not allow machine with network device queue greater than 65535", func() {
			dm := defaultMachine()
			dm.Spec.Network = &NetworkSpec{
				NetworkDevices: []NetworkDevice{{
					Bridge: new("vmbr0"),
					Queues: new(int32(65536)),
				}},
			}

			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("should be less than or equal to 65535")))
		})

		It("Should allow machine with network device queue between 1 and 65535", func() {
			dm := defaultMachine()
			dm.Spec.Network = &NetworkSpec{
				NetworkDevices: []NetworkDevice{{
					Bridge: new("vmbr0"),
					Queues: new(int32(4)),
				}},
			}

			Expect(k8sClient.Create(context.Background(), dm)).Should(Succeed())
		})

		It("Should allow machine with network device queue unset", func() {
			dm := defaultMachine()
			dm.Spec.Network = &NetworkSpec{
				NetworkDevices: []NetworkDevice{{
					Bridge: new("vmbr0"),
				}},
			}

			Expect(k8sClient.Create(context.Background(), dm)).Should(Succeed())
		})
	})

	Context("VMIDRange", func() {
		It("Should only allow spec.vmIDRange.start >= 100", func() {
			dm := defaultMachine()
			dm.Spec.VMIDRange = &VMIDRange{
				Start: 1,
			}
			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("should be greater than or equal to 100")))
		})
		It("Should only allow spec.vmIDRange.end >= 100", func() {
			dm := defaultMachine()
			dm.Spec.VMIDRange = &VMIDRange{
				End: 1,
			}
			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("should be greater than or equal to 100")))
		})
		It("Should only allow spec.vmIDRange.end >= spec.vmIDRange.start", func() {
			dm := defaultMachine()
			dm.Spec.VMIDRange = &VMIDRange{
				Start: 101,
				End:   100,
			}
			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("should be greater than or equal to start")))
		})
		It("Should only allow spec.vmIDRange.start if spec.vmIDRange.end is set", func() {
			dm := defaultMachine()
			dm.Spec.VMIDRange = &VMIDRange{
				Start: 100,
			}
			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("spec.vmIDRange.end: Required value")))
		})
		It("Should only allow spec.vmIDRange.end if spec.vmIDRange.start is set", func() {
			dm := defaultMachine()
			dm.Spec.VMIDRange = &VMIDRange{
				End: 100,
			}
			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("spec.vmIDRange.start: Required value")))
		})
	})

	Context("Tags", func() {
		It("should disallow invalid tags", func() {
			dm := defaultMachine()
			dm.Spec.Tags = []string{"foo=bar"}
			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("Invalid value")))

			dm.Spec.Tags = []string{"foo$bar"}
			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("Invalid value")))

			dm.Spec.Tags = []string{"foo^bar"}
			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("Invalid value")))

			dm.Spec.Tags = []string{"foo bar"}
			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("Invalid value")))

			dm.Spec.Tags = []string{"foo "}
			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("Invalid value")))
		})

		It("Should not allow duplicated tags", func() {
			dm := defaultMachine()
			dm.Spec.Tags = []string{"foo", "bar", "foo"}
			Expect(k8sClient.Create(context.Background(), dm)).Should(MatchError(ContainSubstring("Duplicate value")))
			dm.Spec.Tags = []string{"foo", "bar"}
			Expect(k8sClient.Create(context.Background(), dm)).To(Succeed())
		})
	})

	Context("TemplateMatchPolicy", func() {
		It("defaults to exact when TemplateSelector is nil", func() {
			dm := defaultMachine()
			dm.Spec.TemplateSelector = nil
			Expect(dm.GetTemplateMatchPolicy()).To(Equal(TemplateMatchPolicyExact))
		})

		It("defaults to exact when MatchPolicy is empty", func() {
			dm := defaultMachine()
			dm.Spec.TemplateSource.SourceNode = nil
			dm.Spec.TemplateSource.TemplateID = nil
			dm.Spec.TemplateSelector = &TemplateSelector{MatchTags: []string{"test"}}
			Expect(dm.GetTemplateMatchPolicy()).To(Equal(TemplateMatchPolicyExact))
		})

		It("returns subset when MatchPolicy is subset", func() {
			dm := defaultMachine()
			dm.Spec.TemplateSource.SourceNode = nil
			dm.Spec.TemplateSource.TemplateID = nil
			dm.Spec.TemplateSelector = &TemplateSelector{MatchTags: []string{"test"}, MatchPolicy: TemplateMatchPolicySubset}
			Expect(dm.GetTemplateMatchPolicy()).To(Equal(TemplateMatchPolicySubset))
		})
	})
})

// vrfRoutingMachine returns defaultMachine with a VRF holding one route and one
// routing policy, all with valid table IDs and metrics.
func vrfRoutingMachine() *ProxmoxMachine {
	dm := defaultMachine()
	dm.Spec.Network = &NetworkSpec{
		NetworkDevices: []NetworkDevice{{}},
		VirtualNetworkDevices: VirtualNetworkDevices{
			VRFs: []VRFDevice{{
				Name:  "vrf-blue",
				Table: 100,
				Routing: Routing{
					Routes: []RouteSpec{{
						To:  new("10.0.0.0/24"),
						Via: new("10.0.0.1"),
					}},
					RoutingPolicy: []RoutingPolicySpec{{
						From: new("10.0.0.0/24"),
					}},
				},
			}},
		},
	}
	return dm
}
