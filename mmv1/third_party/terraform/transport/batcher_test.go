package transport

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRequestBatcher_batchSingle(t *testing.T) {
	testBasicCountBatches(t, "test-single", 1)
}

func TestRequestBatcher_batchMultiple(t *testing.T) {
	testBasicCountBatches(t, "test-multiple", 10)
}

func TestRequestBatcher_disableBatching(t *testing.T) {
	testBatcher := NewRequestBatcher(
		"testBatcher",
		context.Background(),
		&BatchingConfig{
			SendAfter:      time.Duration(1) * time.Second,
			EnableBatching: false,
		})

	testCombine := func(currV interface{}, toAddV interface{}) (interface{}, error) {
		return currV.(int) + toAddV.(int), nil
	}

	testSendBatch := func(name string, body interface{}) (interface{}, error) {
		return fmt.Sprintf("%s: %d", name, body), nil
	}

	wg := sync.WaitGroup{}
	wg.Add(3)

	for i := 0; i < 3; i++ {
		go func(idx int) {
			defer wg.Done()

			req := &BatchRequest{
				DebugId:      fmt.Sprintf("Test Single Requests #%d", idx),
				ResourceName: "testNoBatching",
				Body:         1,
				CombineF:     testCombine,
				SendF:        testSendBatch,
			}

			respV, err := testBatcher.SendRequestWithTimeout(
				"testDisableBatching", req, time.Duration(1)*time.Second)
			if err != nil {
				t.Errorf("got unexpected error %s", err)
			}
			resp, ok := respV.(string)
			if !ok {
				t.Errorf("test returned an non-string response: %v", resp)
			}
			if resp != "testNoBatching: 1" {
				t.Errorf("expected single request response, got %s", resp)
			}
		}(i)
	}
}

func TestRequestBatcher_errInCombine(t *testing.T) {
	testBatcher := NewRequestBatcher(
		"testBatcher",
		context.Background(),
		&BatchingConfig{
			SendAfter:      time.Duration(5) * time.Second,
			EnableBatching: true,
		})

	combineErrText := "this is an expected error in combine"
	testCombine := func(_ interface{}, _ interface{}) (interface{}, error) {
		return nil, errors.New(combineErrText)
	}

	// sendBatchF is no-op
	testSendBatch := func(_ string, _ interface{}) (interface{}, error) {
		return nil, nil
	}

	wg := sync.WaitGroup{}
	wg.Add(2)

	// First call should no-op.
	go func() {
		defer wg.Done()

		req := &BatchRequest{
			DebugId:      "errInCombine first",
			ResourceName: "test-resource",
			Body:         nil,
			CombineF:     testCombine,
			SendF:        testSendBatch,
		}

		_, err := testBatcher.SendRequestWithTimeout("testCombineErr", req, time.Duration(10)*time.Second)
		if err != nil {
			t.Errorf("expected no error, got: %s", err)
		}
	}()

	// Second call should fail when being combined with original batch
	go func() {
		time.Sleep(time.Second)
		defer wg.Done()

		req := &BatchRequest{
			DebugId:      "errInCombine second",
			ResourceName: "test-resource",
			Body:         nil,
			CombineF:     testCombine,
			SendF:        testSendBatch,
		}

		_, err := testBatcher.SendRequestWithTimeout("testCombineErr", req, time.Duration(10)*time.Second)
		if err == nil {
			t.Errorf("expected error, got none")
		} else if !strings.Contains(err.Error(), combineErrText) {
			t.Errorf("error does not contain expected error %s. Got: %s", combineErrText, err)
		}
	}()

	wg.Wait()
}

func TestRequestBatcher_errInSend(t *testing.T) {
	testBatcher := NewRequestBatcher(
		"testBatcher",
		context.Background(),
		&BatchingConfig{
			SendAfter:      time.Duration(5) * time.Second,
			EnableBatching: true,
		})

	// combineF keeps track of the batched indexes
	testCombine := func(body interface{}, toAdd interface{}) (interface{}, error) {
		return append(body.([]int), toAdd.([]int)...), nil
	}

	failIdx := 0
	testResource := "RESOURCE-SEND-ERROR"
	expectedErrMsg := fmt.Sprintf("Error - batch %q contains idx %d", testResource, failIdx)

	testSendBatch := func(resourceName string, body interface{}) (interface{}, error) {
		log.Printf("[DEBUG] sendBatch body: %+v", body)
		for _, v := range body.([]int) {
			if v == failIdx {
				return nil, fmt.Errorf("%s", expectedErrMsg)
			}
		}
		return nil, nil
	}

	numRequests := 3

	wg := sync.WaitGroup{}
	wg.Add(numRequests)

	for i := 0; i < numRequests; i++ {
		go func(idx int) {
			defer wg.Done()

			req := &BatchRequest{
				DebugId:      fmt.Sprintf("sendError %d", idx),
				ResourceName: testResource,
				Body:         []int{idx},
				CombineF:     testCombine,
				SendF:        testSendBatch,
			}

			_, err := testBatcher.SendRequestWithTimeout("batchSendError", req, time.Duration(10)*time.Second)
			// Requests without index 0 should have succeeded
			if idx == failIdx {
				// We expect an error
				if err == nil {
					t.Errorf("expected error for request %d, got none", idx)
				}
				// Check error message
				if !strings.Contains(err.Error(), expectedErrMsg) {
					t.Errorf("expected error %q to contain %q", err, expectedErrMsg)
				}
			} else {

				// We shouldn't get error for non-failure index
				if err != nil {
					t.Errorf("expected request %d to succeed, got error: %v", idx, err)
				}
			}
		}(i)
	}

	wg.Wait()
}

func TestRequestBatcher_errTimeout(t *testing.T) {
	testBatcher := NewRequestBatcher(
		"testBatcher",
		context.Background(),
		&BatchingConfig{
			SendAfter:      time.Duration(5) * time.Second,
			EnableBatching: true,
		})

	testResource := "resource for send error"

	// no-op
	testCombine := func(v interface{}, _ interface{}) (interface{}, error) {
		return v, nil
	}
	// no-op
	testSendBatch := func(resourceName string, cnt interface{}) (interface{}, error) {
		return nil, nil
	}

	wg := sync.WaitGroup{}
	wg.Add(1)

	go func() {
		defer wg.Done()

		req := &BatchRequest{
			DebugId:      fmt.Sprintf("timeout test"),
			ResourceName: testResource,
			Body:         1,
			CombineF:     testCombine,
			SendF:        testSendBatch,
		}

		_, err := testBatcher.SendRequestWithTimeout("batchTimeout", req, time.Duration(1)*time.Second)
		if err == nil {
			t.Errorf("expected error, got none")
		} else if !strings.Contains(err.Error(), "timed out") {
			t.Errorf("expected timeout error, got %v", err)
		}
	}()

	wg.Wait()
}

func testBasicCountBatches(t *testing.T, testName string, numBatches int) {
	testBatcher := NewRequestBatcher(
		"testBatcher",
		context.Background(),
		&BatchingConfig{
			SendAfter:      time.Duration(1) * time.Second,
			EnableBatching: true,
		})

	testCombine := func(currV interface{}, toAddV interface{}) (interface{}, error) {
		return currV.(int) + toAddV.(int), nil
	}

	testSendBatch := func(name string, body interface{}) (interface{}, error) {
		return fmt.Sprintf("%s: %d", name, body), nil
	}

	wg := sync.WaitGroup{}
	wg.Add(numBatches)

	for i := 0; i < numBatches; i++ {
		go func(idx int) {
			defer wg.Done()

			req := &BatchRequest{
				DebugId:      fmt.Sprintf("Test '%s' Request #%d", testName, idx),
				ResourceName: testName,
				Body:         1,
				CombineF:     testCombine,
				SendF:        testSendBatch,
			}

			respV, err := testBatcher.SendRequestWithTimeout("testBatching", req, time.Duration(6)*time.Second)
			if err != nil {
				t.Errorf("got unexpected error %s", err)
			}
			resp, ok := respV.(string)
			if !ok {
				t.Errorf("test returned an non-string response: %v", resp)
			}
			expected := fmt.Sprintf("%s: %d", testName, numBatches)
			if resp != expected {
				t.Errorf("expected response %s, got %s", expected, resp)
			}
		}(i)
	}
}

func TestRequestBatcher_deterministicOrder(t *testing.T) {
	cases := []struct {
		name  string
		order []string
	}{
		{name: "sorted", order: []string{"a", "b", "c"}},
		{name: "reverse", order: []string{"c", "b", "a"}},
		{name: "interleaved", order: []string{"b", "c", "a"}},
	}

	combine := func(currV, toAddV interface{}) (interface{}, error) {
		return slices.Concat(currV.([]string), toAddV.([]string)), nil
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			testBatcher := NewRequestBatcher(
				"testBatcher",
				ctx,
				&BatchingConfig{
					SendAfter:      100 * time.Millisecond,
					EnableBatching: true,
				})

			var got []string
			send := func(_ string, body interface{}) (interface{}, error) {
				got = slices.Clone(body.([]string))
				return got, nil
			}

			var reqs []*BatchRequest
			var chs []<-chan batchResponse
			for _, id := range tc.order {
				req := &BatchRequest{
					DebugId:      "req-" + id,
					ResourceName: "res",
					Body:         []string{id},
					CombineF:     combine,
					SendF:        send,
				}
				reqs = append(reqs, req)
				ch, err := testBatcher.registerBatchRequest("k", req)
				if err != nil {
					t.Fatalf("registerBatchRequest(%q) failed: %v", id, err)
				}
				chs = append(chs, ch)
			}

			for i, ch := range chs {
				resp := <-ch
				if resp.err != nil {
					t.Fatalf("subscriber %d got unexpected error: %v", i, resp.err)
				}
			}

			want := []string{"a", "b", "c"}
			if !slices.Equal(got, want) {
				t.Fatalf("combined batch body = %v, want %v", got, want)
			}
			for i, req := range reqs {
				if !slices.Equal(req.Body.([]string), []string{tc.order[i]}) {
					t.Errorf("request %d Body was mutated: got %v, want [%s]", i, req.Body, tc.order[i])
				}
			}
		})
	}
}

func TestRequestBatcher_deterministicOrderEqualDebugIdPreservesArrival(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	testBatcher := NewRequestBatcher(
		"testBatcher",
		ctx,
		&BatchingConfig{
			SendAfter:      100 * time.Millisecond,
			EnableBatching: true,
		})

	combine := func(currV, toAddV interface{}) (interface{}, error) {
		return slices.Concat(currV.([]string), toAddV.([]string)), nil
	}

	var got []string
	send := func(_ string, body interface{}) (interface{}, error) {
		got = slices.Clone(body.([]string))
		return got, nil
	}

	inputs := []struct {
		debugId string
		val     string
	}{
		{debugId: "same", val: "first"},
		{debugId: "same", val: "second"},
		{debugId: "earlier", val: "zero"},
	}

	var chs []<-chan batchResponse
	for _, in := range inputs {
		ch, err := testBatcher.registerBatchRequest("k", &BatchRequest{
			DebugId:      in.debugId,
			ResourceName: "res",
			Body:         []string{in.val},
			CombineF:     combine,
			SendF:        send,
		})
		if err != nil {
			t.Fatalf("registerBatchRequest(%q) failed: %v", in.val, err)
		}
		chs = append(chs, ch)
	}

	for _, ch := range chs {
		if resp := <-ch; resp.err != nil {
			t.Fatalf("unexpected error: %v", resp.err)
		}
	}

	want := []string{"zero", "first", "second"}
	if !slices.Equal(got, want) {
		t.Fatalf("combined batch body = %v, want %v", got, want)
	}
}

func TestRequestBatcher_deterministicSingleRetryOrder(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	testBatcher := NewRequestBatcher(
		"testBatcher",
		ctx,
		&BatchingConfig{
			SendAfter:      100 * time.Millisecond,
			EnableBatching: true,
		})

	combine := func(currV, toAddV interface{}) (interface{}, error) {
		return slices.Concat(currV.([]string), toAddV.([]string)), nil
	}

	var retryOrder []string
	send := func(_ string, body interface{}) (interface{}, error) {
		items := body.([]string)
		if len(items) > 1 {
			return nil, errors.New("simulated batch failure")
		}
		retryOrder = append(retryOrder, items[0])
		return items[0], nil
	}

	var chs []<-chan batchResponse
	for _, id := range []string{"c", "a", "b"} {
		ch, err := testBatcher.registerBatchRequest("k", &BatchRequest{
			DebugId:      "req-" + id,
			ResourceName: "res",
			Body:         []string{id},
			CombineF:     combine,
			SendF:        send,
		})
		if err != nil {
			t.Fatalf("registerBatchRequest(%q) failed: %v", id, err)
		}
		chs = append(chs, ch)
	}

	for _, ch := range chs {
		if resp := <-ch; resp.err != nil {
			t.Fatalf("unexpected retry error: %v", resp.err)
		}
	}

	want := []string{"a", "b", "c"}
	if !slices.Equal(retryOrder, want) {
		t.Fatalf("single retry order = %v, want %v", retryOrder, want)
	}
}

func TestRequestBatcher_errInCombinePreservesExistingBatch(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	testBatcher := NewRequestBatcher(
		"testBatcher",
		ctx,
		&BatchingConfig{
			SendAfter:      100 * time.Millisecond,
			EnableBatching: true,
		})

	combine := func(currV, toAddV interface{}) (interface{}, error) {
		curr, ok := currV.([]string)
		if !ok {
			return nil, errors.New("bad curr type")
		}
		toAdd, ok := toAddV.([]string)
		if !ok {
			return nil, errors.New("bad toAdd type")
		}
		return slices.Concat(curr, toAdd), nil
	}

	var got []string
	send := func(_ string, body interface{}) (interface{}, error) {
		got = slices.Clone(body.([]string))
		return got, nil
	}

	chC, err := testBatcher.registerBatchRequest("k", &BatchRequest{
		DebugId:      "req-c",
		ResourceName: "res",
		Body:         []string{"c"},
		CombineF:     combine,
		SendF:        send,
	})
	if err != nil {
		t.Fatalf("registerBatchRequest(c) failed: %v", err)
	}

	chA, err := testBatcher.registerBatchRequest("k", &BatchRequest{
		DebugId:      "req-a",
		ResourceName: "res",
		Body:         []string{"a"},
		CombineF:     combine,
		SendF:        send,
	})
	if err != nil {
		t.Fatalf("registerBatchRequest(a) failed: %v", err)
	}

	_, err = testBatcher.registerBatchRequest("k", &BatchRequest{
		DebugId:      "req-b",
		ResourceName: "res",
		Body:         123, // wrong type triggers CombineF error
		CombineF:     combine,
		SendF:        send,
	})
	if err == nil || !strings.Contains(err.Error(), "bad toAdd type") {
		t.Fatalf("expected combine error, got: %v", err)
	}

	if resp := <-chC; resp.err != nil {
		t.Fatalf("subscriber c got unexpected error: %v", resp.err)
	}
	if resp := <-chA; resp.err != nil {
		t.Fatalf("subscriber a got unexpected error: %v", resp.err)
	}

	want := []string{"a", "c"}
	if !slices.Equal(got, want) {
		t.Fatalf("combined batch body after failed add = %v, want %v", got, want)
	}
}
