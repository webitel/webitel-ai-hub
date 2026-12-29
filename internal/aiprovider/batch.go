package aiprovider

import (
	"context"
	"sync"
	"sync/atomic"
)

// BatchLimits bounds the calls of a split Embed request. Inputs and Tokens come
// from the capabilities of the model in the catalog; zero means no limit.
type BatchLimits struct {
	// Inputs is the most inputs of one call.
	Inputs int
	// Tokens is the most tokens of one call. The port has no tokenizer, so an
	// input counts as its length in bytes, which does not undercount.
	Tokens int
	// Parallel is the most calls in flight. Below two the calls are sequential.
	Parallel int
}

// Batched returns a client that splits a request into calls of next within the
// limits. The vectors keep the order of the inputs. After a failed call no new
// call starts, and the calls in flight are awaited, because the vendor bills
// them anyway. The usage of all calls is returned, and the finished vectors
// travel in a PartialEmbedError. next must be safe for concurrent use.
func Batched(next EmbedClient, limits BatchLimits) EmbedClient {
	return batched{next: next, limits: limits}
}

type batched struct {
	next   EmbedClient
	limits BatchLimits
}

type embedPart struct {
	offset int
	inputs []string

	resp  EmbedResponse
	usage EmbedUsage
	err   error
}

// split cuts inputs into parts within the limits. An input over the token limit
// on its own gets a part of its own, and the vendor decides about it.
func (l BatchLimits) split(inputs []string) []embedPart {
	var parts []embedPart

	start, tokens := 0, 0

	for i, in := range inputs {
		full := l.Inputs > 0 && i-start == l.Inputs
		heavy := l.Tokens > 0 && tokens+len(in) > l.Tokens

		if i > start && (full || heavy) {
			parts = append(parts, embedPart{offset: start, inputs: inputs[start:i]})
			start, tokens = i, 0
		}

		tokens += len(in)
	}

	return append(parts, embedPart{offset: start, inputs: inputs[start:]})
}

// Embed implements EmbedClient.
func (b batched) Embed(ctx context.Context, req EmbedRequest) (EmbedResponse, EmbedUsage, error) {
	parts := b.limits.split(req.Inputs)
	if len(parts) == 1 {
		resp, usage, err := b.next.Embed(ctx, req)
		if err == nil {
			err = CheckEmbedCount(len(resp.Vectors), len(req.Inputs))
		}

		if err != nil {
			return EmbedResponse{}, usage, err
		}

		return resp, usage, nil
	}

	return joinParts(parts[:b.run(ctx, req, parts)], len(req.Inputs))
}

// run calls the parts in order and returns how many it started.
func (b batched) run(ctx context.Context, req EmbedRequest, parts []embedPart) int {
	var (
		wg      sync.WaitGroup
		failed  atomic.Bool
		started int
	)

	slots := make(chan struct{}, max(1, b.limits.Parallel))

	for i := range parts {
		slots <- struct{}{}

		if failed.Load() {
			break
		}

		started++

		part, call := &parts[i], req
		call.Inputs = part.inputs

		wg.Go(func() {
			part.resp, part.usage, part.err = b.next.Embed(ctx, call)

			// A short answer would shift every later vector onto a wrong input.
			if part.err == nil {
				part.err = CheckEmbedCount(len(part.resp.Vectors), len(part.inputs))
			}

			if part.err != nil {
				failed.Store(true)
			}

			<-slots
		})
	}

	wg.Wait()

	return started
}

// joinParts merges the answers of the started calls in input order.
func joinParts(parts []embedPart, inputs int) (EmbedResponse, EmbedUsage, error) {
	var (
		out   EmbedResponse
		total EmbedUsage
		first error
	)

	for _, p := range parts {
		total.Tokens += p.usage.Tokens
		total.Chunks += p.usage.Chunks

		if p.err != nil {
			if first == nil {
				first = p.err
			}

			continue
		}

		if len(out.Vectors) == 0 {
			out.Meta = p.resp.Meta
		}

		for i, v := range p.resp.Vectors {
			out.Vectors = append(out.Vectors, Embedding{Index: p.offset + i, Vector: v.Vector})
		}
	}

	if first == nil {
		return out, total, nil
	}

	if len(out.Vectors) == 0 {
		return EmbedResponse{}, total, first
	}

	return EmbedResponse{}, total, &PartialEmbedError{
		Vectors: out.Vectors, Total: inputs, Err: first,
	}
}
