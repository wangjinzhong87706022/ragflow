//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.

package knowledge_compile

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// GraphRecompileRequest asks for one document's graph products to be rebuilt
// from the chunks already stored for that document. Parser and Chunker are not
// run; only the graph/mindmap compilation templates configured on the document
// are re-executed.
type GraphRecompileRequest struct {
	TenantID   string
	DatasetID  string
	DocumentID string
}

// GraphRecompileResult reports what a graph-only recompile wrote and removed.
type GraphRecompileResult struct {
	DocumentID string   `json:"document_id"`
	Templates  []string `json:"templates"`
	Variants   []string `json:"variants"`
	Entities   int      `json:"entities"`
	Relations  int      `json:"relations"`
	Written    int      `json:"written"`
	Deleted    int      `json:"deleted"`
}

// GraphRecompiler rebuilds one document's graph products from its stored
// chunks and refreshes the dataset-level merged graph.
type GraphRecompiler func(context.Context, GraphRecompileRequest) (*GraphRecompileResult, error)

// ErrGraphRecompilerNotConfigured is returned when the composition root has not
// installed a graph recompiler.
var ErrGraphRecompilerNotConfigured = errors.New("knowledge_compile: graph recompiler is not configured")

var graphRecompilerState struct {
	sync.RWMutex
	recompiler GraphRecompiler
}

// SetGraphRecompiler installs the document-level graph recompiler owned by the
// task composition root. Pass nil to clear it.
func SetGraphRecompiler(recompiler GraphRecompiler) {
	graphRecompilerState.Lock()
	graphRecompilerState.recompiler = recompiler
	graphRecompilerState.Unlock()
}

// RecompileDocumentGraph recompiles one document's graph products without
// rerunning the document parser or chunker.
func RecompileDocumentGraph(ctx context.Context, request GraphRecompileRequest) (*GraphRecompileResult, error) {
	request.TenantID = strings.TrimSpace(request.TenantID)
	request.DatasetID = strings.TrimSpace(request.DatasetID)
	request.DocumentID = strings.TrimSpace(request.DocumentID)
	if request.TenantID == "" || request.DatasetID == "" || request.DocumentID == "" {
		return nil, fmt.Errorf("knowledge_compile: tenant, dataset, and document ids are required")
	}
	graphRecompilerState.RLock()
	recompiler := graphRecompilerState.recompiler
	graphRecompilerState.RUnlock()
	if recompiler == nil {
		return nil, ErrGraphRecompilerNotConfigured
	}
	return recompiler(ctx, request)
}
