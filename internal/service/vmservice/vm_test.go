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

package vmservice

import (
	"context"
	"fmt"
	"testing"

	lutherproxmox "github.com/luthermonson/go-proxmox"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/cluster-api/util/conditions"
	"sigs.k8s.io/controller-runtime/pkg/client"

	infrav1 "github.com/ionos-cloud/cluster-api-provider-proxmox/api/v1alpha2"
	"github.com/ionos-cloud/cluster-api-provider-proxmox/internal/service/scheduler"
	"github.com/ionos-cloud/cluster-api-provider-proxmox/pkg/proxmox"
	"github.com/ionos-cloud/cluster-api-provider-proxmox/pkg/proxmox/goproxmox"
	"github.com/ionos-cloud/cluster-api-provider-proxmox/pkg/scope"
)

func TestReconcileVM_EverythingReady(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedWaitingForCloudInitReason)
	vm := newRunningVM()
	machineScope.SetVirtualMachineID(int64(vm.VMID))
	machineScope.ProxmoxMachine.Status.BootstrapDataProvided = new(true)
	machineScope.ProxmoxMachine.Status.Initialization.Provisioned = new(true)

	proxmoxClient.EXPECT().GetVM(context.Background(), "node1", int64(123)).Return(vm, nil).Once()
	proxmoxClient.EXPECT().CloudInitStatus(context.Background(), vm).Return(false, nil).Once()
	proxmoxClient.EXPECT().QemuAgentStatus(context.Background(), vm).Return(nil).Once()

	result, err := ReconcileVM(context.Background(), machineScope)
	require.NoError(t, err)

	require.Equal(t, infrav1.VirtualMachineStateReady, result.State)
}

func TestReconcileVM_QemuAgentCheckDisabled(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedWaitingForBootstrapReadyReason)
	vm := newRunningVM()
	machineScope.SetVirtualMachineID(int64(vm.VMID))
	// machineScope.ProxmoxMachine.Status.IPAddresses = map[string]*infrav1.IPAddresses{infrav1.DefaultNetworkDevice: {IPv4: []string{"10.10.10.10"}}}
	machineScope.ProxmoxMachine.Status.BootstrapDataProvided = new(true)
	machineScope.ProxmoxMachine.Status.Initialization.Provisioned = new(true)
	machineScope.ProxmoxMachine.Spec.Checks = &infrav1.ProxmoxMachineChecks{
		SkipQemuGuestAgent: new(true),
	}

	proxmoxClient.EXPECT().GetVM(context.Background(), "node1", int64(123)).Return(vm, nil).Once()
	// proxmoxClient.EXPECT().CloudInitStatus(context.Background(), vm).Return(false, nil).Once()

	result, err := ReconcileVM(context.Background(), machineScope)
	require.NoError(t, err)
	require.Equal(t, infrav1.VirtualMachineStateReady, result.State)
	// require.Equal(t, "10.10.10.10", machineScope.ProxmoxMachine.Status.Addresses[1].Address)
}

func TestReconcileVM_CloudInitCheckDisabled(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedWaitingForCloudInitReason)
	vm := newRunningVM()
	machineScope.SetVirtualMachineID(int64(vm.VMID))
	// machineScope.ProxmoxMachine.Status.IPAddresses = map[string]*infrav1.IPAddresses{infrav1.DefaultNetworkDevice: {IPv4: []string{"10.10.10.10"}}}
	machineScope.ProxmoxMachine.Status.BootstrapDataProvided = new(true)
	machineScope.ProxmoxMachine.Status.Initialization.Provisioned = new(true)
	machineScope.ProxmoxMachine.Spec.Checks = &infrav1.ProxmoxMachineChecks{
		SkipCloudInitStatus: new(true),
	}

	proxmoxClient.EXPECT().GetVM(context.Background(), "node1", int64(123)).Return(vm, nil).Once()
	proxmoxClient.EXPECT().QemuAgentStatus(context.Background(), vm).Return(nil)

	result, err := ReconcileVM(context.Background(), machineScope)
	require.NoError(t, err)

	require.Equal(t, infrav1.VirtualMachineStateReady, result.State)
}

func TestReconcileVM_InitCheckDisabled(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedWaitingForBootstrapReadyReason)
	vm := newRunningVM()
	machineScope.SetVirtualMachineID(int64(vm.VMID))
	// machineScope.ProxmoxMachine.Status.IPAddresses = map[string]*infrav1.IPAddresses{infrav1.DefaultNetworkDevice: {IPv4: []string{"10.10.10.10"}}}
	machineScope.ProxmoxMachine.Status.BootstrapDataProvided = new(true)
	machineScope.ProxmoxMachine.Status.Initialization.Provisioned = new(true)
	machineScope.ProxmoxMachine.Spec.Checks = &infrav1.ProxmoxMachineChecks{
		SkipCloudInitStatus: new(true),
		SkipQemuGuestAgent:  new(true),
	}

	proxmoxClient.EXPECT().GetVM(context.Background(), "node1", int64(123)).Return(vm, nil).Once()

	result, err := ReconcileVM(context.Background(), machineScope)
	require.NoError(t, err)
	require.Equal(t, infrav1.VirtualMachineStateReady, result.State)
	// require.Equal(t, "10.10.10.10", machineScope.ProxmoxMachine.Status.Addresses[1].Address)
}

func TestEnsureVirtualMachine_CreateVM_FullOptions(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningReason)
	machineScope.ProxmoxMachine.Spec.Description = new("test vm")
	machineScope.ProxmoxMachine.Spec.Format = ptr.To(infrav1.TargetStorageFormatRaw)
	machineScope.ProxmoxMachine.Spec.Full = new(true)
	machineScope.ProxmoxMachine.Spec.Pool = new("pool")
	machineScope.ProxmoxMachine.Spec.SnapName = new("snap")
	machineScope.ProxmoxMachine.Spec.Storage = new("storage")
	machineScope.ProxmoxMachine.Spec.AllowedNodes = []string{"node2"}
	expectedOptions := proxmox.VMCloneRequest{
		Node:        "node1",
		Name:        "test",
		Description: "test vm",
		Format:      "raw",
		Full:        true,
		Pool:        "pool",
		SnapName:    "snap",
		Storage:     "storage",
		Target:      "node2",
	}
	response := proxmox.VMCloneResponse{NewID: 123, Task: newTask()}
	proxmoxClient.EXPECT().CloneVM(context.Background(), 123, expectedOptions).Return(response, nil).Once()
	proxmoxClient.EXPECT().GetReservableMemoryBytes(context.Background(), "node2", int64(100)).Return(^uint64(0), nil).Once()

	requeue, err := ensureVirtualMachine(context.Background(), machineScope)
	require.NoError(t, err)
	require.True(t, requeue)

	require.Equal(t, "node2", *machineScope.ProxmoxMachine.Status.ProxmoxNode)
	require.True(t, machineScope.InfraCluster.ProxmoxCluster.HasMachine(machineScope.Name(), false))
	require.Equal(t, "true", machineScope.ProxmoxMachine.Annotations[vmIDAllocatedByControllerAnnotation])
	requireConditionIsFalse(t, machineScope.ProxmoxMachine, infrav1.ProxmoxMachineVirtualMachineProvisionedCondition)
}

func TestEnsureVirtualMachine_CreateVM_CloneAlreadyStarted(t *testing.T) {
	machineScope, _, kubeClient := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningReason)

	// The stored ProxmoxMachine has the previous reconcile's clone, the scope's copy predates it.
	stored := &infrav1.ProxmoxMachine{}
	require.NoError(t, kubeClient.Get(context.Background(), client.ObjectKeyFromObject(machineScope.ProxmoxMachine), stored))
	stored.Spec.VirtualMachineID = new(int64(123))
	require.NoError(t, kubeClient.Update(context.Background(), stored))
	stored.Status.TaskRef = new("UPID:node1:00000001:00000001:00000001:qmclone:123:root@pam:")
	require.NoError(t, kubeClient.Status().Update(context.Background(), stored))

	requeue, err := ensureVirtualMachine(context.Background(), machineScope)
	require.NoError(t, err)
	require.True(t, requeue)
	require.Nil(t, machineScope.ProxmoxMachine.Status.TaskRef)
}

func TestEnsureVirtualMachine_CreateVM_FullOptions_TemplateSelector(t *testing.T) {
	vmTemplateTags := []string{"foo", "bar"}

	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningReason)
	machineScope.ProxmoxMachine.Spec.VirtualMachineCloneSpec = infrav1.VirtualMachineCloneSpec{
		TemplateSource: infrav1.TemplateSource{
			TemplateSelector: &infrav1.TemplateSelector{
				MatchTags: vmTemplateTags,
			},
		},
	}

	machineScope.ProxmoxMachine.Spec.Description = new("test vm")
	machineScope.ProxmoxMachine.Spec.Format = ptr.To(infrav1.TargetStorageFormatRaw)
	machineScope.ProxmoxMachine.Spec.Full = new(true)
	machineScope.ProxmoxMachine.Spec.Pool = new("pool")
	machineScope.ProxmoxMachine.Spec.SnapName = new("snap")
	machineScope.ProxmoxMachine.Spec.Storage = new("storage")
	machineScope.ProxmoxMachine.Spec.AllowedNodes = []string{"node1", "node2"}
	expectedOptions := proxmox.VMCloneRequest{
		Node:        "node1",
		Name:        "test",
		Description: "test vm",
		Format:      "raw",
		Full:        true,
		Pool:        "pool",
		SnapName:    "snap",
		Storage:     "storage",
		Target:      "node2",
	}

	// ResolutionPolicy is not set on the TemplateSelector in this test, so the default
	// policy is "exact". The vmservice must therefore pass "exact" to FindVMTemplateByTags.
	proxmoxClient.EXPECT().
		FindVMTemplateByTags(context.Background(), vmTemplateTags, string(infrav1.TemplateMatchPolicyExact)).
		Return("node1", 123, nil).
		Once()

	response := proxmox.VMCloneResponse{NewID: 123, Task: newTask()}
	proxmoxClient.EXPECT().CloneVM(context.Background(), 123, expectedOptions).Return(response, nil).Once()
	proxmoxClient.EXPECT().GetReservableMemoryBytes(context.Background(), "node1", int64(100)).Return(0, nil).Once()
	proxmoxClient.EXPECT().GetReservableMemoryBytes(context.Background(), "node2", int64(100)).Return(^uint64(0), nil).Once()

	requeue, err := ensureVirtualMachine(context.Background(), machineScope)
	require.NoError(t, err)
	require.True(t, requeue)

	require.Equal(t, "node2", *machineScope.ProxmoxMachine.Status.ProxmoxNode)
	require.True(t, machineScope.InfraCluster.ProxmoxCluster.HasMachine(machineScope.Name(), false))
	requireConditionIsFalse(t, machineScope.ProxmoxMachine, infrav1.ProxmoxMachineVirtualMachineProvisionedCondition)
}

func TestEnsureVirtualMachine_CreateVM_FullOptions_TemplateSelector_VMTemplateNotFound(t *testing.T) {
	ctx := context.Background()
	vmTemplateTags := []string{"foo", "bar"}

	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningReason)
	machineScope.ProxmoxMachine.Spec.VirtualMachineCloneSpec = infrav1.VirtualMachineCloneSpec{
		TemplateSource: infrav1.TemplateSource{
			TemplateSelector: &infrav1.TemplateSelector{
				MatchTags: vmTemplateTags,
			},
		},
	}
	machineScope.ProxmoxMachine.Spec.Description = new("test vm")
	machineScope.ProxmoxMachine.Spec.Format = ptr.To(infrav1.TargetStorageFormatRaw)
	machineScope.ProxmoxMachine.Spec.Full = new(true)
	machineScope.ProxmoxMachine.Spec.Pool = new("pool")
	machineScope.ProxmoxMachine.Spec.SnapName = new("snap")
	machineScope.ProxmoxMachine.Spec.Storage = new("storage")
	machineScope.ProxmoxMachine.Spec.AllowedNodes = []string{"node2"}

	proxmoxClient.EXPECT().FindVMTemplateByTags(context.Background(), vmTemplateTags, "exact").Return("", -1, goproxmox.ErrTemplateNotFound).Once()
	proxmoxClient.EXPECT().GetReservableMemoryBytes(context.Background(), "node2", int64(100)).Return(^uint64(0), nil).Once()

	_, err := createVM(ctx, machineScope)

	require.Error(t, err)
	require.Contains(t, err.Error(), "VM template not found")
	// After v1beta2 migration, error reporting uses conditions instead of FailureReason/FailureMessage.
	cond := conditions.Get(machineScope.ProxmoxMachine, infrav1.ProxmoxMachineVirtualMachineProvisionedCondition)
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionFalse, cond.Status)
}

func TestEnsureVirtualMachine_CreateVM_SelectNode(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningReason)
	machineScope.InfraCluster.ProxmoxCluster.Spec.AllowedNodes = []string{"node1", "node2", "node3"}

	selectNextNode = func(context.Context, *scope.MachineScope) (string, error) {
		return "node3", nil
	}
	t.Cleanup(func() { selectNextNode = scheduler.ScheduleVM })

	expectedOptions := proxmox.VMCloneRequest{Node: "node1", Name: "test", Target: "node3", Full: true}
	response := proxmox.VMCloneResponse{NewID: 123, Task: newTask()}
	proxmoxClient.EXPECT().CloneVM(context.Background(), 123, expectedOptions).Return(response, nil).Once()

	requeue, err := ensureVirtualMachine(context.Background(), machineScope)
	require.NoError(t, err)
	require.True(t, requeue)

	require.Equal(t, "node3", *machineScope.ProxmoxMachine.Status.ProxmoxNode)
	require.True(t, machineScope.InfraCluster.ProxmoxCluster.HasMachine(machineScope.Name(), false))
	requireConditionIsFalse(t, machineScope.ProxmoxMachine, infrav1.ProxmoxMachineVirtualMachineProvisionedCondition)
}

func TestEnsureVirtualMachine_CreateVM_SelectNode_MachineAllowedNodes(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningReason)
	machineScope.InfraCluster.ProxmoxCluster.Spec.AllowedNodes = []string{"node1", "node2", "node3", "node4"}
	machineScope.ProxmoxMachine.Spec.AllowedNodes = []string{"node1", "node2"}

	selectNextNode = func(context.Context, *scope.MachineScope) (string, error) {
		return "node2", nil
	}
	t.Cleanup(func() { selectNextNode = scheduler.ScheduleVM })

	expectedOptions := proxmox.VMCloneRequest{Node: "node1", Name: "test", Target: "node2", Full: true}
	response := proxmox.VMCloneResponse{NewID: 123, Task: newTask()}
	proxmoxClient.EXPECT().CloneVM(context.Background(), 123, expectedOptions).Return(response, nil).Once()

	requeue, err := ensureVirtualMachine(context.Background(), machineScope)
	require.NoError(t, err)
	require.True(t, requeue)

	require.Equal(t, "node2", *machineScope.ProxmoxMachine.Status.ProxmoxNode)
	require.True(t, machineScope.InfraCluster.ProxmoxCluster.HasMachine(machineScope.Name(), false))
	requireConditionIsFalse(t, machineScope.ProxmoxMachine, infrav1.ProxmoxMachineVirtualMachineProvisionedCondition)
}

func TestEnsureVirtualMachine_CreateVM_SelectNode_InsufficientMemory(t *testing.T) {
	machineScope, _, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningReason)
	machineScope.InfraCluster.ProxmoxCluster.Spec.AllowedNodes = []string{"node1"}

	selectNextNode = func(context.Context, *scope.MachineScope) (string, error) {
		return "", fmt.Errorf("error: %w", scheduler.InsufficientMemoryError{})
	}
	t.Cleanup(func() { selectNextNode = scheduler.ScheduleVM })

	_, err := ensureVirtualMachine(context.Background(), machineScope)
	require.Error(t, err)

	require.False(t, machineScope.InfraCluster.ProxmoxCluster.HasMachine(machineScope.Name(), false))
	requireConditionIsFalse(t, machineScope.ProxmoxMachine, infrav1.ProxmoxMachineVirtualMachineProvisionedCondition)
	require.True(t, machineScope.HasFailed())
}

func TestEnsureVirtualMachine_CreateVM_VMIDRange(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningReason)
	machineScope.ProxmoxMachine.Spec.VMIDRange = &infrav1.VMIDRange{
		Start: 1000,
		End:   1002,
	}

	expectedOptions := proxmox.VMCloneRequest{Node: "node1", NewID: 1001, Name: "test", Full: true}
	response := proxmox.VMCloneResponse{Task: newTask(), NewID: int64(1001)}
	proxmoxClient.Mock.On("CheckID", context.Background(), int64(1000)).Return(false, nil)
	proxmoxClient.Mock.On("CheckID", context.Background(), int64(1001)).Return(true, nil)
	proxmoxClient.EXPECT().CloneVM(context.Background(), 123, expectedOptions).Return(response, nil).Once()

	requeue, err := ensureVirtualMachine(context.Background(), machineScope)
	require.NoError(t, err)
	require.True(t, requeue)

	require.Equal(t, int64(1001), machineScope.ProxmoxMachine.GetVirtualMachineID())
	require.True(t, machineScope.InfraCluster.ProxmoxCluster.HasMachine(machineScope.Name(), false))
	requireConditionIsFalse(t, machineScope.ProxmoxMachine, infrav1.ProxmoxMachineVirtualMachineProvisionedCondition)
}

func TestEnsureVirtualMachine_CreateVM_AfterCloningFailed(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningFailedReason)

	expectedOptions := proxmox.VMCloneRequest{Node: "node1", Name: "test", Full: true}
	response := proxmox.VMCloneResponse{NewID: 123, Task: newTask()}
	proxmoxClient.EXPECT().CloneVM(context.Background(), 123, expectedOptions).Return(response, nil).Once()

	requeue, err := ensureVirtualMachine(context.Background(), machineScope)
	require.NoError(t, err)
	require.True(t, requeue)

	// The next steps run only from Cloning.
	require.Equal(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningReason,
		conditions.GetReason(machineScope.ProxmoxMachine, infrav1.ProxmoxMachineVirtualMachineProvisionedCondition))
	require.Empty(t, conditions.Get(machineScope.ProxmoxMachine, infrav1.ProxmoxMachineVirtualMachineProvisionedCondition).Message)

	// Once the clone task is done, the VM is found and provisioning goes on.
	machineScope.ProxmoxMachine.Status.TaskRef = nil
	vm := newStoppedVM()
	vm.VMID = 123
	vm.VirtualMachineConfig.Description = machineScope.ProxmoxMachine.GetName()
	proxmoxClient.EXPECT().GetVM(context.Background(), "node1", int64(123)).Return(vm, nil).Once()

	requeue, err = ensureVirtualMachine(context.Background(), machineScope)
	require.NoError(t, err)
	require.False(t, requeue)

	requeue, err = reconcileVirtualMachineConfig(context.Background(), machineScope)
	require.NoError(t, err)
	require.False(t, requeue)
	require.Equal(t, infrav1.ProxmoxMachineVirtualMachineProvisionedWaitingForDiskReconciliationReason,
		conditions.GetReason(machineScope.ProxmoxMachine, infrav1.ProxmoxMachineVirtualMachineProvisionedCondition))
}

// A machine left on CloningFailed with an existing VM, for example one stuck on
// it before this fix, resumes provisioning instead of skipping every step.
func TestReconcileVM_CloningFailedWithExistingVMResumes(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningFailedReason)
	vm := newStoppedVM()
	vm.VMID = 123
	vm.VirtualMachineConfig.Description = machineScope.ProxmoxMachine.GetName()
	machineScope.SetVirtualMachineID(int64(vm.VMID))

	proxmoxClient.EXPECT().GetVM(context.Background(), "node1", int64(123)).Return(vm, nil)
	proxmoxClient.EXPECT().HasActiveTask(context.Background(), vm).Return(false, nil)

	result, err := ReconcileVM(context.Background(), machineScope)
	require.NoError(t, err)
	require.NotEqual(t, infrav1.VirtualMachineStateReady, result.State)
	reason := conditions.GetReason(machineScope.ProxmoxMachine, infrav1.ProxmoxMachineVirtualMachineProvisionedCondition)
	require.NotEqual(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningFailedReason, reason)
	require.NotEqual(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningReason, reason)
}

func TestEnsureVirtualMachine_CreateVM_VMIDRangeExhausted(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningReason)
	machineScope.ProxmoxMachine.Spec.VMIDRange = &infrav1.VMIDRange{
		Start: 1000,
		End:   1002,
	}

	proxmoxClient.Mock.On("CheckID", context.Background(), int64(1000)).Return(false, nil)
	proxmoxClient.Mock.On("CheckID", context.Background(), int64(1001)).Return(false, nil)
	proxmoxClient.Mock.On("CheckID", context.Background(), int64(1002)).Return(false, nil)

	requeue, err := ensureVirtualMachine(context.Background(), machineScope)
	require.ErrorIs(t, err, ErrNoVMIDInRangeFree)
	require.False(t, requeue)
	require.Equal(t, int64(-1), machineScope.ProxmoxMachine.GetVirtualMachineID())
	// Retried, not failed for good: VMIDs free up as other machines go.
	require.Equal(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningFailedReason,
		conditions.GetReason(machineScope.ProxmoxMachine, infrav1.ProxmoxMachineVirtualMachineProvisionedCondition))
	require.False(t, machineScope.HasFailed())
}

func TestEnsureVirtualMachine_CreateVM_VMIDRangeCheckExisting(t *testing.T) {
	machineScope, proxmoxClient, kubeClient := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningReason)
	machineScope.ProxmoxMachine.Spec.VMIDRange = &infrav1.VMIDRange{
		Start: 1000,
		End:   1002,
	}

	// Add a VM with ID 1000.
	// Make sure the check for a free vmid skips 1000 by ensuring the Proxmox CheckID function isn't called more than once.
	// It is called once when reconciling this test vm.
	vm := newRunningVM()
	vm.Name = "vm1000"
	proxmoxClient.EXPECT().GetVM(context.Background(), "", int64(1000)).Return(vm, nil).Once()
	proxmoxClient.Mock.On("CheckID", context.Background(), int64(1000)).Return(false, nil).Once()
	infraMachine := infrav1.ProxmoxMachine{
		ObjectMeta: metav1.ObjectMeta{
			Name: "vm1000",
		},
		Spec: infrav1.ProxmoxMachineSpec{
			VirtualMachineID: new(int64(1000)),
		},
	}
	machine := clusterv1.Machine{
		ObjectMeta: metav1.ObjectMeta{
			Name: "vm1000",
		},
		Spec: clusterv1.MachineSpec{
			InfrastructureRef: clusterv1.ContractVersionedObjectReference{
				Kind: "ProxmoxMachine",
				Name: "vm1000",
			},
		},
	}
	machineScopeVMThousand, err := scope.NewMachineScope(scope.MachineScopeParams{
		Client:         kubeClient,
		Logger:         machineScope.Logger,
		Cluster:        machineScope.Cluster,
		Machine:        &machine,
		InfraCluster:   machineScope.InfraCluster,
		ProxmoxMachine: &infraMachine,
		IPAMHelper:     machineScope.IPAMHelper,
	})
	require.NoError(t, err)
	machineScopeVMThousand.SetVirtualMachineID(1000)
	_, err = ensureVirtualMachine(context.Background(), machineScopeVMThousand)
	require.NoError(t, err)

	expectedOptions := proxmox.VMCloneRequest{Node: "node1", NewID: 1002, Name: "test", Full: true}
	response := proxmox.VMCloneResponse{Task: newTask(), NewID: int64(1002)}
	proxmoxClient.EXPECT().CloneVM(context.Background(), 123, expectedOptions).Return(response, nil).Once()
	proxmoxClient.Mock.On("CheckID", context.Background(), int64(1001)).Return(false, nil).Once()
	proxmoxClient.Mock.On("CheckID", context.Background(), int64(1002)).Return(true, nil).Once()

	requeue, err := ensureVirtualMachine(context.Background(), machineScope)
	require.NoError(t, err)
	require.True(t, requeue)
	require.Equal(t, int64(1002), machineScope.ProxmoxMachine.GetVirtualMachineID())
}

func TestEnsureVirtualMachine_FindVM(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningReason)
	machineScope.SetVirtualMachineID(123)
	vm := newStoppedVM()
	vm.VirtualMachineConfig.SMBios1 = "uuid=56603c36-46b9-4608-90ae-c731c15eae64"

	proxmoxClient.EXPECT().GetVM(context.Background(), "node1", int64(123)).Return(vm, nil).Once()

	requeue, err := ensureVirtualMachine(context.Background(), machineScope)
	require.NoError(t, err)
	require.False(t, requeue)

	require.Equal(t, vm, machineScope.VirtualMachine)
	require.Equal(t, "proxmox://56603c36-46b9-4608-90ae-c731c15eae64", machineScope.GetProviderID())
}

func TestEnsureVirtualMachine_UpdateVMLocation_Error(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningReason)
	machineScope.SetVirtualMachineID(123)

	proxmoxClient.EXPECT().GetVM(context.Background(), "node1", int64(123)).Return(nil, fmt.Errorf("not found")).Once()
	proxmoxClient.EXPECT().FindVMResource(context.Background(), uint64(123)).Return(nil, fmt.Errorf("unavailalbe")).Once()

	_, err := ensureVirtualMachine(context.Background(), machineScope)
	require.Error(t, err)
}

func TestEnsureVirtualMachine_VMIDCollisionRecovers(t *testing.T) {
	ctx := context.Background()
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningReason)
	machineScope.SetVirtualMachineID(123)
	machineScope.ProxmoxMachine.Status.ProxmoxNode = new("node2")
	machineScope.SetAnnotation(vmIDAllocatedByControllerAnnotation, "true")
	machineScope.InfraCluster.ProxmoxCluster.AddNodeLocation(infrav1.NodeLocation{
		Machine: corev1.LocalObjectReference{Name: machineScope.Name()},
		Node:    "node2",
	}, false)

	foreignVM := newRunningVM()
	foreignVM.Name = t.Name()
	foreignVM.VirtualMachineConfig.Name = foreignVM.Name
	vmResource := newVMResource()
	vmResource.Name = foreignVM.Name

	proxmoxClient.EXPECT().GetVM(ctx, "node2", int64(123)).Return(nil, fmt.Errorf("not found")).Once()
	proxmoxClient.EXPECT().FindVMResource(ctx, uint64(123)).Return(vmResource, nil).Once()
	proxmoxClient.EXPECT().GetVM(ctx, "node1", int64(123)).Return(foreignVM, nil).Once()

	requeue, err := ensureVirtualMachine(ctx, machineScope)
	require.Error(t, err)
	require.False(t, requeue)
	require.False(t, machineScope.HasFailed())
	require.Equal(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningReason,
		conditions.GetReason(machineScope.ProxmoxMachine, infrav1.ProxmoxMachineVirtualMachineProvisionedCondition))
	require.Equal(t, int64(-1), machineScope.GetVirtualMachineID())
	require.Nil(t, machineScope.ProxmoxMachine.Status.ProxmoxNode)
	require.NotContains(t, machineScope.ProxmoxMachine.Annotations, vmIDAllocatedByControllerAnnotation)
	require.False(t, machineScope.InfraCluster.ProxmoxCluster.HasMachine(machineScope.Name(), false))
}

func TestEnsureVirtualMachine_VMIDCollisionAtRecordedNodeRecovers(t *testing.T) {
	ctx := context.Background()
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningReason)
	machineScope.SetVirtualMachineID(123)
	machineScope.ProxmoxMachine.Status.ProxmoxNode = new("node1")
	machineScope.SetAnnotation(vmIDAllocatedByControllerAnnotation, "true")
	machineScope.InfraCluster.ProxmoxCluster.AddNodeLocation(infrav1.NodeLocation{
		Machine: corev1.LocalObjectReference{Name: machineScope.Name()},
		Node:    "node1",
	}, false)

	foreignVM := newRunningVM()
	foreignVM.Name = t.Name()
	proxmoxClient.EXPECT().GetVM(ctx, "node1", int64(123)).Return(foreignVM, nil).Once()

	requeue, err := ensureVirtualMachine(ctx, machineScope)
	require.ErrorIs(t, err, ErrVMIDCollision)
	require.False(t, requeue)
	require.False(t, machineScope.HasFailed())
	require.Equal(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningReason,
		conditions.GetReason(machineScope.ProxmoxMachine, infrav1.ProxmoxMachineVirtualMachineProvisionedCondition))
	require.Equal(t, int64(-1), machineScope.GetVirtualMachineID())
	require.Nil(t, machineScope.ProxmoxMachine.Status.ProxmoxNode)
	require.NotContains(t, machineScope.ProxmoxMachine.Annotations, vmIDAllocatedByControllerAnnotation)
	require.False(t, machineScope.InfraCluster.ProxmoxCluster.HasMachine(machineScope.Name(), false))
}

func TestReconcileVirtualMachineConfig_NoConfig(t *testing.T) {
	machineScope, _, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningReason)
	vm := newStoppedVM()
	vm.VirtualMachineConfig.Description = machineScope.ProxmoxMachine.GetName()
	machineScope.SetVirtualMachine(vm)

	requeue, err := reconcileVirtualMachineConfig(context.Background(), machineScope)
	require.NoError(t, err)
	require.False(t, requeue)
	require.Equal(t, infrav1.ProxmoxMachineVirtualMachineProvisionedWaitingForDiskReconciliationReason,
		conditions.GetReason(machineScope.ProxmoxMachine, infrav1.ProxmoxMachineVirtualMachineProvisionedCondition))
}

// A VM that needs no configuration, such as one whose configure task's status update was lost,
// must go on to be started rather than be reported ready.
func TestReconcileVM_NoConfigChangeIsNotReady(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningReason)
	vm := newStoppedVM()
	vm.VMID = 123
	vm.VirtualMachineConfig.Description = machineScope.ProxmoxMachine.GetName()
	machineScope.SetVirtualMachineID(int64(vm.VMID))

	proxmoxClient.EXPECT().GetVM(context.Background(), "node1", int64(123)).Return(vm, nil)
	proxmoxClient.EXPECT().HasActiveTask(context.Background(), vm).Return(false, nil)

	result, err := ReconcileVM(context.Background(), machineScope)
	require.NoError(t, err)
	require.NotEqual(t, infrav1.VirtualMachineStateReady, result.State)
	require.NotEqual(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningReason,
		conditions.GetReason(machineScope.ProxmoxMachine, infrav1.ProxmoxMachineVirtualMachineProvisionedCondition))
}

func TestReconcileVirtualMachineConfig_ApplyConfig(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningReason)
	machineScope.ProxmoxMachine.Spec.Description = new("test vm")
	machineScope.ProxmoxMachine.Spec.NumSockets = new(int32(4))
	machineScope.ProxmoxMachine.Spec.NumCores = new(int32(4))
	machineScope.ProxmoxMachine.Spec.MemoryMiB = new(int32(16 * 1024))
	machineScope.ProxmoxMachine.Spec.Network = &infrav1.NetworkSpec{
		NetworkDevices: []infrav1.NetworkDevice{
			{Name: "net0", Bridge: new("vmbr0"), Model: new("virtio"), MTU: new(int32(1500))},
			{Name: "net1", Bridge: new("vmbr1"), Model: new("virtio"), MTU: new(int32(1500))},
		},
	}

	vm := newStoppedVM()
	task := newTask()
	machineScope.SetVirtualMachine(vm)
	expectedOptions := []any{
		proxmox.VirtualMachineOption{Name: optionSockets, Value: *machineScope.ProxmoxMachine.Spec.NumSockets},
		proxmox.VirtualMachineOption{Name: optionCores, Value: *machineScope.ProxmoxMachine.Spec.NumCores},
		proxmox.VirtualMachineOption{Name: optionMemory, Value: *machineScope.ProxmoxMachine.Spec.MemoryMiB},
		proxmox.VirtualMachineOption{Name: optionDescription, Value: machineScope.ProxmoxMachine.Spec.Description},
		proxmox.VirtualMachineOption{Name: "net0", Value: formatNetworkDevice("virtio", "vmbr0", new(int32(1500)), nil, nil)},
		proxmox.VirtualMachineOption{Name: "net1", Value: formatNetworkDevice("virtio", "vmbr1", new(int32(1500)), nil, nil)},
	}

	proxmoxClient.EXPECT().ConfigureVM(context.Background(), vm, expectedOptions...).Return(task, nil).Once()

	requeue, err := reconcileVirtualMachineConfig(context.Background(), machineScope)
	require.NoError(t, err)
	require.True(t, requeue)
	require.EqualValues(t, task.UPID, *machineScope.ProxmoxMachine.Status.TaskRef)
}

func TestReconcileVirtualMachineConfigTags(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningReason)

	// CASE: Multiple tags
	machineScope.ProxmoxMachine.Spec.Tags = []string{"tag1", "tag2"}

	vm := newStoppedVM()
	vm.VirtualMachineConfig.Tags = "tag0"
	task := newTask()
	machineScope.SetVirtualMachine(vm)
	expectedOptions := []any{
		proxmox.VirtualMachineOption{Name: optionTags, Value: "tag0;tag1;tag2"},
	}

	proxmoxClient.EXPECT().ConfigureVM(context.Background(), vm, expectedOptions...).Return(task, nil).Once()

	requeue, err := reconcileVirtualMachineConfig(context.Background(), machineScope)
	require.NoError(t, err)
	require.True(t, requeue)
	require.EqualValues(t, task.UPID, *machineScope.ProxmoxMachine.Status.TaskRef)

	// CASE: empty Tags
	machineScope.ProxmoxMachine.Spec.Tags = []string{}
	machineScope.ProxmoxMachine.Spec.Description = new("test vm")
	vm = newStoppedVM()
	vm.VirtualMachineConfig.Tags = "tag0"
	task = newTask()
	machineScope.SetVirtualMachine(vm)
	expectedOptions = []any{
		proxmox.VirtualMachineOption{Name: optionDescription, Value: machineScope.ProxmoxMachine.Spec.Description},
	}

	proxmoxClient.EXPECT().ConfigureVM(context.Background(), vm, expectedOptions...).Return(task, nil).Once()

	// reset stateMachine to before VirtualMachineConfig
	conditions.Set(machineScope.ProxmoxMachine, metav1.Condition{
		Type:   infrav1.ProxmoxMachineVirtualMachineProvisionedCondition,
		Status: metav1.ConditionFalse,
		Reason: infrav1.ProxmoxMachineVirtualMachineProvisionedCloningReason,
	})

	requeue, err = reconcileVirtualMachineConfig(context.Background(), machineScope)
	require.NoError(t, err)
	require.True(t, requeue)
	require.EqualValues(t, task.UPID, *machineScope.ProxmoxMachine.Status.TaskRef)
}

func TestReconcileDisks_RunningVM(t *testing.T) {
	machineScope, _, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedWaitingForDiskReconciliationReason)
	machineScope.ProxmoxMachine.Spec.Disks = &infrav1.Storage{
		BootVolume: &infrav1.DiskSize{Disk: "ide0", SizeGB: 100},
	}
	machineScope.SetVirtualMachine(newRunningVM())

	requeue, err := reconcileDisks(context.Background(), machineScope)
	require.NoError(t, err)
	require.False(t, requeue)
}

func TestReconcileDisks_ResizeDisk(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedWaitingForDiskReconciliationReason)
	machineScope.ProxmoxMachine.Spec.Disks = &infrav1.Storage{
		BootVolume: &infrav1.DiskSize{Disk: "ide0", SizeGB: 100},
	}
	vm := newStoppedVM()
	machineScope.SetVirtualMachine(vm)

	task := newTask()
	proxmoxClient.EXPECT().ResizeDisk(context.Background(), vm, "ide0", machineScope.ProxmoxMachine.Spec.Disks.BootVolume.FormatSize()).Return(task, nil)

	requeue, err := reconcileDisks(context.Background(), machineScope)
	require.NoError(t, err)
	require.True(t, requeue)
	require.Equal(t, string(task.UPID), *machineScope.ProxmoxMachine.Status.TaskRef)
	require.Equal(t, infrav1.ProxmoxMachineVirtualMachineProvisionedWaitingForStaticIPAllocationReason,
		conditions.GetReason(machineScope.ProxmoxMachine, infrav1.ProxmoxMachineVirtualMachineProvisionedCondition))
}

func TestReconcileDisks_ResizeDiskFailed(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedWaitingForDiskReconciliationReason)
	machineScope.ProxmoxMachine.Spec.Disks = &infrav1.Storage{
		BootVolume: &infrav1.DiskSize{Disk: "ide0", SizeGB: 100},
	}
	vm := newStoppedVM()
	machineScope.SetVirtualMachine(vm)

	proxmoxClient.EXPECT().ResizeDisk(context.Background(), vm, "ide0", machineScope.ProxmoxMachine.Spec.Disks.BootVolume.FormatSize()).Return(nil, fmt.Errorf("resize failed"))

	requeue, err := reconcileDisks(context.Background(), machineScope)
	require.Error(t, err)
	require.False(t, requeue)
	require.Nil(t, machineScope.ProxmoxMachine.Status.TaskRef)
}

func TestReconcileVM_WaitsForActiveTask(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedWaitingForDiskReconciliationReason)
	machineScope.ProxmoxMachine.Spec.Disks = &infrav1.Storage{
		BootVolume: &infrav1.DiskSize{Disk: "scsi0", SizeGB: 100},
	}
	vm := newStoppedVM()
	machineScope.SetVirtualMachineID(123)

	proxmoxClient.EXPECT().GetVM(context.Background(), "node1", int64(123)).Return(vm, nil).Once()
	proxmoxClient.EXPECT().HasActiveTask(context.Background(), vm).Return(true, nil).Once()

	result, err := ReconcileVM(context.Background(), machineScope)
	require.NoError(t, err)
	require.Equal(t, infrav1.VirtualMachineStatePending, result.State)
	require.Equal(t, infrav1.ProxmoxMachineVirtualMachineProvisionedWaitingForDiskReconciliationReason,
		conditions.GetReason(machineScope.ProxmoxMachine, infrav1.ProxmoxMachineVirtualMachineProvisionedCondition))
}

func TestReconcileVM_WaitsForCloneLock(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningReason)
	machineScope.ProxmoxMachine.Status.TaskRef = nil
	vm := newStoppedVM()
	vm.Lock = "clone"
	machineScope.SetVirtualMachineID(123)

	proxmoxClient.EXPECT().GetVM(context.Background(), "node1", int64(123)).Return(vm, nil).Once()
	proxmoxClient.EXPECT().HasActiveTask(context.Background(), vm).Return(false, nil).Maybe()

	result, err := ReconcileVM(context.Background(), machineScope)
	require.NoError(t, err)
	require.Equal(t, infrav1.VirtualMachineStatePending, result.State)
	require.Equal(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningReason,
		conditions.GetReason(machineScope.ProxmoxMachine, infrav1.ProxmoxMachineVirtualMachineProvisionedCondition))
}

func TestReconcileVM_ActiveTaskError(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedWaitingForDiskReconciliationReason)
	vm := newStoppedVM()
	machineScope.SetVirtualMachineID(123)

	proxmoxClient.EXPECT().GetVM(context.Background(), "node1", int64(123)).Return(vm, nil).Once()
	proxmoxClient.EXPECT().HasActiveTask(context.Background(), vm).Return(false, fmt.Errorf("unavailable")).Once()

	_, err := ReconcileVM(context.Background(), machineScope)
	require.ErrorContains(t, err, "unavailable")
}

func TestReconcileMachineAddresses_IPv4(t *testing.T) {
	machineScope, _, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedWaitingForClusterAPIMachineAddressesReason)
	vm := newRunningVM()
	machineScope.SetVirtualMachine(vm)
	machineScope.SetVirtualMachineID(int64(vm.VMID))
	machineScope.ProxmoxMachine.Status.IPAddresses = []infrav1.IPAddressesSpec{{
		NetName: string(infrav1.DefaultNetworkDevice),
		IPv4:    []string{"10.10.10.10"},
	}, {
		NetName: "default",
		IPv4:    []string{"10.10.10.10"},
	}}
	machineScope.ProxmoxMachine.Status.BootstrapDataProvided = new(true)

	require.NoError(t, reconcileMachineAddresses(machineScope))
	require.Equal(t, machineScope.ProxmoxMachine.Status.Addresses[0].Address, machineScope.ProxmoxMachine.GetName())
	require.Equal(t, machineScope.ProxmoxMachine.Status.Addresses[1].Address, "10.10.10.10")
}

func TestReconcileMachineAddresses_IPv6(t *testing.T) {
	machineScope, _, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedWaitingForClusterAPIMachineAddressesReason)
	machineScope.InfraCluster.ProxmoxCluster.Spec.IPv4Config = nil
	machineScope.InfraCluster.ProxmoxCluster.Spec.IPv6Config = &infrav1.IPConfigSpec{
		Addresses: []string{"2001:db8::/64"},
		Prefix:    64,
		Gateway:   "2001:db8::1",
	}

	vm := newRunningVM()
	machineScope.SetVirtualMachine(vm)
	machineScope.SetVirtualMachineID(int64(vm.VMID))
	machineScope.ProxmoxMachine.Status.IPAddresses = []infrav1.IPAddressesSpec{{
		NetName: string(infrav1.DefaultNetworkDevice),
		IPv6:    []string{"2001:db8::2"},
	}, {
		NetName: "default",
		IPv6:    []string{"2001:db8::2"},
	}}
	machineScope.ProxmoxMachine.Status.BootstrapDataProvided = new(true)

	require.NoError(t, reconcileMachineAddresses(machineScope))
	require.Equal(t, machineScope.ProxmoxMachine.Status.Addresses[0].Address, machineScope.ProxmoxMachine.GetName())
	require.Equal(t, machineScope.ProxmoxMachine.Status.Addresses[1].Address, "2001:db8::2")
}

func TestReconcileMachineAddresses_DualStack(t *testing.T) {
	machineScope, _, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedWaitingForClusterAPIMachineAddressesReason)
	machineScope.InfraCluster.ProxmoxCluster.Spec.IPv6Config = &infrav1.IPConfigSpec{
		Addresses: []string{"2001:db8::/64"},
		Prefix:    64,
		Gateway:   "2001:db8::1",
	}

	vm := newRunningVM()
	machineScope.SetVirtualMachine(vm)
	machineScope.SetVirtualMachineID(int64(vm.VMID))
	machineScope.ProxmoxMachine.Status.IPAddresses = []infrav1.IPAddressesSpec{{
		NetName: string(infrav1.DefaultNetworkDevice),
		IPv4:    []string{"10.10.10.10"},
		IPv6:    []string{"2001:db8::2"},
	}, {
		NetName: "default",
		IPv4:    []string{"10.10.10.10"},
		IPv6:    []string{"2001:db8::2"},
	}}
	machineScope.ProxmoxMachine.Status.BootstrapDataProvided = new(true)

	require.NoError(t, reconcileMachineAddresses(machineScope))
	require.Equal(t, machineScope.ProxmoxMachine.Status.Addresses[0].Address, machineScope.ProxmoxMachine.GetName())
	require.Equal(t, machineScope.ProxmoxMachine.Status.Addresses[1].Address, "10.10.10.10")
	require.Equal(t, machineScope.ProxmoxMachine.Status.Addresses[2].Address, "2001:db8::2")
}

func TestReconcileVirtualMachineConfigVLAN(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningReason)
	machineScope.ProxmoxMachine.Spec.NumSockets = new(int32(4))
	machineScope.ProxmoxMachine.Spec.NumCores = new(int32(4))
	machineScope.ProxmoxMachine.Spec.MemoryMiB = new(int32(16 * 1024))
	machineScope.ProxmoxMachine.Spec.Network = &infrav1.NetworkSpec{
		NetworkDevices: []infrav1.NetworkDevice{
			{Name: infrav1.NetName("net0"), Bridge: new("vmbr0"), Model: new("virtio"), VLAN: new(int32(100))},
			{Name: infrav1.NetName("net1"), Bridge: new("vmbr1"), Model: new("virtio"), VLAN: new(int32(100))},
		},
	}

	vm := newStoppedVM()
	task := newTask()
	machineScope.SetVirtualMachine(vm)
	expectedOptions := []any{
		proxmox.VirtualMachineOption{Name: optionSockets, Value: *machineScope.ProxmoxMachine.Spec.NumSockets},
		proxmox.VirtualMachineOption{Name: optionCores, Value: *machineScope.ProxmoxMachine.Spec.NumCores},
		proxmox.VirtualMachineOption{Name: optionMemory, Value: *machineScope.ProxmoxMachine.Spec.MemoryMiB},
		proxmox.VirtualMachineOption{Name: "net0", Value: formatNetworkDevice("virtio", "vmbr0", nil, new(int32(100)), nil)},
		proxmox.VirtualMachineOption{Name: "net1", Value: formatNetworkDevice("virtio", "vmbr1", nil, new(int32(100)), nil)},
	}

	proxmoxClient.EXPECT().ConfigureVM(context.TODO(), vm, expectedOptions...).Return(task, nil).Once()

	requeue, err := reconcileVirtualMachineConfig(context.TODO(), machineScope)
	require.NoError(t, err)
	require.True(t, requeue)
	require.EqualValues(t, task.UPID, *machineScope.ProxmoxMachine.Status.TaskRef)
}

func TestReconcileVirtualMachineConfigQueue(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedCloningReason)
	machineScope.ProxmoxMachine.Spec.NumSockets = new(int32(4))
	machineScope.ProxmoxMachine.Spec.NumCores = new(int32(4))
	machineScope.ProxmoxMachine.Spec.MemoryMiB = new(int32(16 * 1024))
	machineScope.ProxmoxMachine.Spec.Network = &infrav1.NetworkSpec{
		NetworkDevices: []infrav1.NetworkDevice{
			{Name: infrav1.NetName("net0"), Bridge: new("vmbr0"), Model: new("virtio"), VLAN: new(int32(100)), Queues: new(int32(4))},
			{Name: infrav1.NetName("net1"), Bridge: new("vmbr1"), Model: new("virtio"), VLAN: new(int32(100)), Queues: new(int32(4))},
		},
	}

	vm := newStoppedVM()
	task := newTask()
	machineScope.SetVirtualMachine(vm)
	expectedOptions := []any{
		proxmox.VirtualMachineOption{Name: optionSockets, Value: *machineScope.ProxmoxMachine.Spec.NumSockets},
		proxmox.VirtualMachineOption{Name: optionCores, Value: *machineScope.ProxmoxMachine.Spec.NumCores},
		proxmox.VirtualMachineOption{Name: optionMemory, Value: *machineScope.ProxmoxMachine.Spec.MemoryMiB},
		proxmox.VirtualMachineOption{Name: "net0", Value: formatNetworkDevice("virtio", "vmbr0", nil, new(int32(100)), new(int32(4)))},
		proxmox.VirtualMachineOption{Name: "net1", Value: formatNetworkDevice("virtio", "vmbr1", nil, new(int32(100)), new(int32(4)))},
	}

	proxmoxClient.EXPECT().ConfigureVM(context.TODO(), vm, expectedOptions...).Return(task, nil).Once()

	requeue, err := reconcileVirtualMachineConfig(context.TODO(), machineScope)
	require.NoError(t, err)
	require.True(t, requeue)
	require.EqualValues(t, task.UPID, *machineScope.ProxmoxMachine.Status.TaskRef)
}

func TestReconcileDisks_UnmountCloudInitISO(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedWaitingForBootstrapReadyReason)

	vm := newRunningVM()
	vm.VirtualMachineConfig.IDEs = map[string]string{"ide0": "local:iso/cloud-init.iso,media=cdrom"}
	machineScope.SetVirtualMachine(vm)

	proxmoxClient.EXPECT().UnmountCloudInitISO(context.Background(), vm, "ide0").Return(nil)

	require.NoError(t, unmountCloudInitISO(context.Background(), machineScope))
}

func TestReconcileVM_CloudInitFailed(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedWaitingForCloudInitReason)
	vm := newRunningVM()
	machineScope.SetVirtualMachineID(int64(vm.VMID))
	machineScope.ProxmoxMachine.Status.IPAddresses = []infrav1.IPAddressesSpec{{
		NetName: string(infrav1.DefaultNetworkDevice),
		IPv4:    []string{"10.10.10.10"},
	}, {
		NetName: "default",
		IPv4:    []string{"10.10.10.10"},
	}}
	machineScope.ProxmoxMachine.Status.BootstrapDataProvided = new(true)
	machineScope.ProxmoxMachine.Status.Initialization.Provisioned = new(true)

	proxmoxClient.EXPECT().GetVM(context.Background(), "node1", int64(123)).Return(vm, nil).Once()
	proxmoxClient.EXPECT().CloudInitStatus(context.Background(), vm).Return(false, goproxmox.ErrCloudInitFailed).Once()
	proxmoxClient.EXPECT().QemuAgentStatus(context.Background(), vm).Return(nil).Once()

	_, err := ReconcileVM(context.Background(), machineScope)
	require.Error(t, err)
	// After v1beta2 migration, error reporting uses conditions instead of FailureReason/FailureMessage.
	cond := conditions.Get(machineScope.ProxmoxMachine, infrav1.ProxmoxMachineVirtualMachineProvisionedCondition)
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionFalse, cond.Status)
}

func TestReconcileVM_CloudInitFailedWrapped(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedWaitingForCloudInitReason)
	vm := newRunningVM()
	machineScope.SetVirtualMachineID(int64(vm.VMID))
	machineScope.ProxmoxMachine.Status.IPAddresses = []infrav1.IPAddressesSpec{{
		NetName: string(infrav1.DefaultNetworkDevice),
		IPv4:    []string{"10.10.10.10"},
	}, {
		NetName: "default",
		IPv4:    []string{"10.10.10.10"},
	}}
	machineScope.ProxmoxMachine.Status.BootstrapDataProvided = new(true)
	machineScope.ProxmoxMachine.Status.Initialization.Provisioned = new(true)

	proxmoxClient.EXPECT().GetVM(context.Background(), "node1", int64(123)).Return(vm, nil).Once()
	proxmoxClient.EXPECT().CloudInitStatus(context.Background(), vm).Return(false, fmt.Errorf("wrapped: %w", goproxmox.ErrCloudInitFailed)).Once()
	proxmoxClient.EXPECT().QemuAgentStatus(context.Background(), vm).Return(nil).Once()

	_, err := ReconcileVM(context.Background(), machineScope)
	require.Error(t, err)

	cond := conditions.Get(machineScope.ProxmoxMachine, infrav1.ProxmoxMachineVirtualMachineProvisionedCondition)
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionFalse, cond.Status)
	require.Equal(t, infrav1.ProxmoxMachineVirtualMachineProvisionedVMProvisionFailedReason, cond.Reason)
}

func TestReconcileVM_CloudInitRunning(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedWaitingForCloudInitReason)
	vm := newRunningVM()
	machineScope.SetVirtualMachineID(int64(vm.VMID))
	machineScope.ProxmoxMachine.Status.IPAddresses = []infrav1.IPAddressesSpec{{
		NetName: string(infrav1.DefaultNetworkDevice),
		IPv4:    []string{"10.10.10.10"},
	}, {
		NetName: "default",
		IPv4:    []string{"10.10.10.10"},
	}}
	machineScope.ProxmoxMachine.Status.BootstrapDataProvided = new(true)
	machineScope.ProxmoxMachine.Status.Initialization.Provisioned = new(true)

	proxmoxClient.EXPECT().GetVM(context.Background(), "node1", int64(123)).Return(vm, nil).Once()
	proxmoxClient.EXPECT().CloudInitStatus(context.Background(), vm).Return(true, nil).Once()
	proxmoxClient.EXPECT().QemuAgentStatus(context.Background(), vm).Return(nil).Once()

	result, err := ReconcileVM(context.Background(), machineScope)
	require.NoError(t, err)
	require.Equal(t, infrav1.VirtualMachineStatePending, result.State)
}

// This test is supposed to test the entire state machine transition.
func TestReconcileVM_StateMachine(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTest(t)
	vm := newStoppedVM()
	vm.VirtualMachineConfig.IDEs = map[string]string{"ide0": "local:iso/cloud-init.iso,media=cdrom"}

	machineScope.InfraCluster.ProxmoxCluster.Spec.IPv6Config = &infrav1.IPConfigSpec{
		Addresses: []string{"2001:db8::/64"},
		Prefix:    64,
		Gateway:   "2001:db8::1",
	}

	machineScope.ProxmoxMachine.Spec.Description = new("test vm")
	machineScope.ProxmoxMachine.Spec.Format = ptr.To(infrav1.TargetStorageFormatRaw)
	machineScope.ProxmoxMachine.Spec.Full = new(true)
	machineScope.ProxmoxMachine.Spec.Pool = new("pool")
	machineScope.ProxmoxMachine.Spec.SnapName = new("snap")
	machineScope.ProxmoxMachine.Spec.Storage = new("storage")
	machineScope.ProxmoxMachine.Spec.AllowedNodes = []string{"node1", "node2"}
	machineScope.ProxmoxMachine.Spec.NumSockets = new(int32(1))
	machineScope.ProxmoxMachine.Spec.NumCores = new(int32(1))
	machineScope.ProxmoxMachine.Spec.MemoryMiB = new(int32(1024))
	machineScope.ProxmoxMachine.Spec.Disks = &infrav1.Storage{
		BootVolume: &infrav1.DiskSize{
			Disk:   "scsi0",
			SizeGB: 50,
		},
	}

	task := newTask()

	// Round 0: no VM exists yet; CloneVM creates one and requeues for the task to complete.
	proxmoxClient.EXPECT().GetReservableMemoryBytes(context.Background(), "node1", int64(100)).Return(0, nil).Once()
	proxmoxClient.EXPECT().GetReservableMemoryBytes(context.Background(), "node2", int64(100)).Return(^uint64(0), nil).Once()
	proxmoxClient.EXPECT().CloneVM(context.Background(), 123, proxmox.VMCloneRequest{
		Node:        "node1",
		Name:        "test",
		Description: "test vm",
		Format:      "raw",
		Full:        true,
		Pool:        "pool",
		SnapName:    "snap",
		Storage:     "storage",
		Target:      "node2",
	}).Return(proxmox.VMCloneResponse{NewID: 123, Task: task}, nil).Once()

	result, err := ReconcileVM(context.Background(), machineScope)
	require.NoError(t, err)
	require.Equal(t, infrav1.VirtualMachineStatePending, result.State)
	require.Equal(
		t,
		infrav1.ProxmoxMachineVirtualMachineProvisionedCloningReason,
		conditions.GetReason(
			machineScope.ProxmoxMachine,
			infrav1.ProxmoxMachineVirtualMachineProvisionedCondition,
		),
	)

	// Round 1: clone task complete; ConfigureVM sets VM options and requeues.
	proxmoxClient.EXPECT().GetTask(context.Background(), "result").Return(task, nil).Once()
	proxmoxClient.EXPECT().GetVM(context.Background(), "node2", int64(123)).Return(vm, nil).Once()
	proxmoxClient.EXPECT().HasActiveTask(context.Background(), vm).Return(false, nil).Once()

	expectedVMConfigureRequest := []any{
		proxmox.VirtualMachineOption{Name: optionSockets, Value: *machineScope.ProxmoxMachine.Spec.NumSockets},
		proxmox.VirtualMachineOption{Name: optionCores, Value: *machineScope.ProxmoxMachine.Spec.NumCores},
		proxmox.VirtualMachineOption{Name: optionMemory, Value: *machineScope.ProxmoxMachine.Spec.MemoryMiB},
		proxmox.VirtualMachineOption{Name: optionDescription, Value: machineScope.ProxmoxMachine.Spec.Description},
	}

	proxmoxClient.EXPECT().ConfigureVM(context.Background(), vm, expectedVMConfigureRequest...).Return(task, nil).Once()

	result, err = ReconcileVM(context.Background(), machineScope)
	require.NoError(t, err)
	require.Equal(t, infrav1.VirtualMachineStatePending, result.State)
	require.Equal(
		t,
		infrav1.ProxmoxMachineVirtualMachineProvisionedWaitingForDiskReconciliationReason,
		conditions.GetReason(
			machineScope.ProxmoxMachine,
			infrav1.ProxmoxMachineVirtualMachineProvisionedCondition,
		),
	)

	// Round 2: ConfigureVM task has completed; reconcileDisks starts the boot volume resize
	// and requeues, so reconcileIPAddresses waits for the resize task.
	proxmoxClient.EXPECT().GetTask(context.Background(), "result").Return(task, nil).Once()
	proxmoxClient.EXPECT().GetVM(context.Background(), "node2", int64(123)).Return(vm, nil).Once()
	proxmoxClient.EXPECT().HasActiveTask(context.Background(), vm).Return(false, nil).Once()
	proxmoxClient.EXPECT().ResizeDisk(context.Background(), vm, "scsi0", "50G").Return(task, nil).Once()

	result, err = ReconcileVM(context.Background(), machineScope)
	require.NoError(t, err)
	require.Equal(t, infrav1.VirtualMachineStatePending, result.State)
	require.Equal(t, string(task.UPID), *machineScope.ProxmoxMachine.Status.TaskRef)
	require.Equal(
		t,
		infrav1.ProxmoxMachineVirtualMachineProvisionedWaitingForStaticIPAllocationReason,
		conditions.GetReason(
			machineScope.ProxmoxMachine,
			infrav1.ProxmoxMachineVirtualMachineProvisionedCondition,
		),
	)

	// Once the resize task has completed, reconcileIPAddresses advances the state to
	// WaitingForBootstrapData. We're not mocking the entirety of a network setup.
	proxmoxClient.EXPECT().GetTask(context.Background(), "result").Return(task, nil).Once()
	proxmoxClient.EXPECT().GetVM(context.Background(), "node2", int64(123)).Return(vm, nil).Once()
	proxmoxClient.EXPECT().HasActiveTask(context.Background(), vm).Return(false, nil).Once()

	result, err = ReconcileVM(context.Background(), machineScope)
	require.NoError(t, err)
	require.Equal(t, infrav1.VirtualMachineStatePending, result.State)
	require.Equal(
		t,
		infrav1.ProxmoxMachineVirtualMachineProvisionedWaitingForBootstrapDataReconciliationReason,
		conditions.GetReason(
			machineScope.ProxmoxMachine,
			infrav1.ProxmoxMachineVirtualMachineProvisionedCondition,
		),
	)

	// Round 3: manually move the state machine forwards one step as
	// we're not testing bootstrap.go.
	conditions.Set(
		machineScope.ProxmoxMachine,
		metav1.Condition{
			Type:   infrav1.ProxmoxMachineVirtualMachineProvisionedCondition,
			Status: metav1.ConditionFalse,
			Reason: infrav1.ProxmoxMachineVirtualMachineProvisionedWaitingForVMPowerUpReason,
		},
	)

	proxmoxClient.EXPECT().GetVM(context.Background(), "node2", int64(123)).Return(vm, nil).Once()
	proxmoxClient.EXPECT().HasActiveTask(context.Background(), vm).Return(false, nil).Once()
	proxmoxClient.EXPECT().StartVM(context.Background(), vm).Return(newTask(), nil).Once()

	// Provide IPAddresses fields to fake network bootstrap.
	machineScope.ProxmoxMachine.Status.IPAddresses = []infrav1.IPAddressesSpec{{
		NetName: string(infrav1.DefaultNetworkDevice),
		IPv4:    []string{"192.0.2.10"},
		IPv6:    []string{"2001:db8::2"},
	}, {
		NetName: "default",
		IPv4:    []string{"192.0.2.10"},
		IPv6:    []string{"2001:db8::2"},
	}}
	machineScope.ProxmoxMachine.Status.BootstrapDataProvided = new(true)

	result, err = ReconcileVM(context.Background(), machineScope)
	require.NoError(t, err)
	require.Equal(t, infrav1.VirtualMachineStatePending, result.State)
	require.Equal(
		t,
		infrav1.ProxmoxMachineVirtualMachineProvisionedWaitingForVMPowerUpReason,
		conditions.GetReason(
			machineScope.ProxmoxMachine,
			infrav1.ProxmoxMachineVirtualMachineProvisionedCondition,
		),
	)

	// Round 4: StartVM task has completed; the VM is now running. reconcilePowerState
	// sees it's already up and advances, then reconcileMachineAddresses sets addresses,
	// and checkCloudInitStatus finds cloud-init done.
	vm.Status = lutherproxmox.StatusVirtualMachineRunning
	vm.QMPStatus = lutherproxmox.StatusVirtualMachineRunning

	proxmoxClient.EXPECT().GetTask(context.Background(), "result").Return(task, nil).Once()
	proxmoxClient.EXPECT().GetVM(context.Background(), "node2", int64(123)).Return(vm, nil).Once()
	proxmoxClient.EXPECT().QemuAgentStatus(context.Background(), vm).Return(nil).Once()
	proxmoxClient.EXPECT().CloudInitStatus(context.Background(), vm).Return(false, nil).Once()

	result, err = ReconcileVM(context.Background(), machineScope)
	require.NoError(t, err)
	require.Equal(t, infrav1.VirtualMachineStateReady, result.State)
	require.Equal(
		t,
		infrav1.ProxmoxMachineVirtualMachineProvisionedWaitingForBootstrapReadyReason,
		conditions.GetReason(
			machineScope.ProxmoxMachine,
			infrav1.ProxmoxMachineVirtualMachineProvisionedCondition,
		),
	)

	// Round 5: cloud-init has finished and the ISO is ready to be unmounted.
	// The CAPI machine has become available with a node reference.
	conditions.Set(machineScope.Machine, metav1.Condition{
		Type:   string(clusterv1.AvailableCondition),
		Status: metav1.ConditionTrue,
		Reason: "Available",
	})
	machineScope.Machine.Status.NodeRef = clusterv1.MachineNodeReference{Name: "node2"}

	proxmoxClient.EXPECT().GetVM(context.Background(), "node2", int64(123)).Return(vm, nil).Once()
	proxmoxClient.EXPECT().UnmountCloudInitISO(context.Background(), vm, "ide0").Return(nil).Once()

	result, err = ReconcileVM(context.Background(), machineScope)
	require.NoError(t, err)

	// Test that reconcileMachineAddresses ran.
	require.Equal(t, machineScope.ProxmoxMachine.GetName(), machineScope.ProxmoxMachine.Status.Addresses[0].Address)
	require.Equal(t, "192.0.2.10", machineScope.ProxmoxMachine.Status.Addresses[1].Address)
	require.Equal(t, "2001:db8::2", machineScope.ProxmoxMachine.Status.Addresses[2].Address)
}

// A start call that fails leaves PoweringOnFailed, which no step starts from either. The next
// reconcile must start the VM again instead of reporting it ready while it is stopped.
func TestReconcileVM_FailedStartIsRetried(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedPoweringOnFailedReason)
	vm := newStoppedVM()
	vm.VMID = 123
	machineScope.SetVirtualMachineID(int64(vm.VMID))

	proxmoxClient.EXPECT().GetVM(context.Background(), "node1", int64(123)).Return(vm, nil)
	proxmoxClient.EXPECT().HasActiveTask(context.Background(), vm).Return(false, nil)
	proxmoxClient.EXPECT().StartVM(context.Background(), vm).Return(newTask(), nil).Once()

	result, err := ReconcileVM(context.Background(), machineScope)
	require.NoError(t, err)
	require.NotEqual(t, infrav1.VirtualMachineStateReady, result.State)
	require.Equal(t, infrav1.ProxmoxMachineVirtualMachineProvisionedWaitingForVMPowerUpReason,
		conditions.GetReason(machineScope.ProxmoxMachine, infrav1.ProxmoxMachineVirtualMachineProvisionedCondition))
	require.NotNil(t, machineScope.ProxmoxMachine.Status.TaskRef)
}

// The same from one step earlier: the start call fails once, and the next reconcile starts the VM.
func TestReconcileVM_FailedStartCallIsRetriedOnNextReconcile(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTestWithCondition(t, infrav1.ProxmoxMachineVirtualMachineProvisionedWaitingForVMPowerUpReason)
	vm := newStoppedVM()
	vm.VMID = 123
	machineScope.SetVirtualMachineID(int64(vm.VMID))

	proxmoxClient.EXPECT().GetVM(context.Background(), "node1", int64(123)).Return(vm, nil)
	proxmoxClient.EXPECT().HasActiveTask(context.Background(), vm).Return(false, nil)
	proxmoxClient.EXPECT().StartVM(context.Background(), vm).Return(nil, fmt.Errorf("start refused")).Once()

	_, err := ReconcileVM(context.Background(), machineScope)
	require.Error(t, err)
	require.Equal(t, infrav1.ProxmoxMachineVirtualMachineProvisionedPoweringOnFailedReason,
		conditions.GetReason(machineScope.ProxmoxMachine, infrav1.ProxmoxMachineVirtualMachineProvisionedCondition))

	proxmoxClient.EXPECT().StartVM(context.Background(), vm).Return(newTask(), nil).Once()

	result, err := ReconcileVM(context.Background(), machineScope)
	require.NoError(t, err)
	require.NotEqual(t, infrav1.VirtualMachineStateReady, result.State)
	require.Equal(t, infrav1.ProxmoxMachineVirtualMachineProvisionedWaitingForVMPowerUpReason,
		conditions.GetReason(machineScope.ProxmoxMachine, infrav1.ProxmoxMachineVirtualMachineProvisionedCondition))
	require.NotNil(t, machineScope.ProxmoxMachine.Status.TaskRef)
}
