/*
Copyright 2024-2025 IONOS Cloud.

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

import "github.com/pkg/errors"

var (
	// ErrCloudInitFailed is returned when cloud-init failed execution.
	ErrCloudInitFailed = errors.New("cloud-init failed execution")

	// ErrTemplateNotFound is returned when a VM template is not found.
	ErrTemplateNotFound = errors.New("VM template not found")

	// ErrVMStopping is returned by DeleteVM when it had to stop the VM first.
	// Call it again to continue the deletion.
	ErrVMStopping = errors.New("VM is being stopped before its deletion")

	// ErrVMImagesRemain is returned by DeleteVM when it kept the VM because
	// disk images may remain that can still be removed. Call it again to retry.
	ErrVMImagesRemain = errors.New("VM disk images remain")
)
