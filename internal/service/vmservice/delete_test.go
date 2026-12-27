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
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/cluster-api/util/conditions"

	infrav1 "github.com/ionos-cloud/cluster-api-provider-proxmox/api/v1alpha2"
	"github.com/ionos-cloud/cluster-api-provider-proxmox/pkg/proxmox/goproxmox"
)

func TestDeleteVM_SuccessNotFound(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTest(t)
	vm := newRunningVM()
	machineScope.ProxmoxMachine.Spec.VirtualMachineID = new(int64(vm.VMID))
	machineScope.InfraCluster.ProxmoxCluster.AddNodeLocation(infrav1.NodeLocation{
		Machine: corev1.LocalObjectReference{Name: machineScope.Name()},
		Node:    "node1",
	}, false)

	proxmoxClient.EXPECT().DeleteVM(context.TODO(), "node1", int64(123)).Return(nil, errors.New("vm does not exist: some reason")).Once()

	require.NoError(t, DeleteVM(context.TODO(), machineScope))
	require.Empty(t, machineScope.ProxmoxMachine.Finalizers)
	require.Empty(t, machineScope.InfraCluster.ProxmoxCluster.GetNode(machineScope.Name(), false))
}

func TestDeleteVM_KeepsMachineUntilVMCanBeDestroyed(t *testing.T) {
	for _, reason := range []error{goproxmox.ErrVMStopping, goproxmox.ErrVMImagesRemain} {
		t.Run(reason.Error(), func(t *testing.T) {
			machineScope, proxmoxClient, _ := setupReconcilerTest(t)
			machineScope.ProxmoxMachine.Spec.VirtualMachineID = new(int64(123))
			machineScope.ProxmoxMachine.Finalizers = []string{infrav1.MachineFinalizer}
			machineScope.InfraCluster.ProxmoxCluster.AddNodeLocation(infrav1.NodeLocation{
				Machine: corev1.LocalObjectReference{Name: machineScope.Name()},
				Node:    "node1",
			}, false)

			// Proxmox uses the words that VMNotFound looks for in storage errors, too.
			err := fmt.Errorf("%w: storage 'nfs' does not exist", reason)
			proxmoxClient.EXPECT().DeleteVM(context.TODO(), "node1", int64(123)).Return(nil, err).Once()

			require.NoError(t, DeleteVM(context.TODO(), machineScope))
			require.Equal(t, []string{infrav1.MachineFinalizer}, machineScope.ProxmoxMachine.Finalizers)
			require.Equal(t, "node1", machineScope.InfraCluster.ProxmoxCluster.GetNode(machineScope.Name(), false))
			condition := conditions.Get(machineScope.ProxmoxMachine, infrav1.ProxmoxMachineVirtualMachineProvisionedCondition)
			require.NotNil(t, condition)
			require.Equal(t, clusterv1.DeletingReason, condition.Reason)
			require.Equal(t, err.Error(), condition.Message)
		})
	}
}

func TestDeleteVM_ReportsFailure(t *testing.T) {
	machineScope, proxmoxClient, _ := setupReconcilerTest(t)
	machineScope.ProxmoxMachine.Spec.VirtualMachineID = new(int64(123))
	machineScope.ProxmoxMachine.Finalizers = []string{infrav1.MachineFinalizer}

	proxmoxClient.EXPECT().DeleteVM(context.TODO(), "node1", int64(123)).Return(nil, errors.New("config is locked")).Once()

	require.ErrorContains(t, DeleteVM(context.TODO(), machineScope), "config is locked")
	require.Equal(t, []string{infrav1.MachineFinalizer}, machineScope.ProxmoxMachine.Finalizers)
	require.Equal(t, infrav1.ProxmoxMachineVirtualMachineProvisionedDeletionFailedReason,
		conditions.GetReason(machineScope.ProxmoxMachine, infrav1.ProxmoxMachineVirtualMachineProvisionedCondition))
}
