package pubsub

import (
	"errors"
	"fmt"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type testStructOne struct {
	Field string
}

type testStructTwo struct {
	Field string
}

func TestSubscribe(t *testing.T) {
	t.Parallel()
	topic := NewTopic()

	msgOne := testStructOne{Field: "value1"}
	msgTwo := testStructTwo{Field: "value2"}

	ch := Subscribe[testStructOne](topic)

	topic.Publish(msgOne, msgTwo)

	msg := <-ch
	assert.IsType(t, testStructOne{}, msg)
	assert.Equal(t, "value1", msg.Field)
}

func TestFilterChan(t *testing.T) {
	t.Parallel()
	topic := NewTopic()

	msgOne := testStructOne{Field: "value1"}
	msgTwo := testStructOne{Field: "value2"}
	msgThree := testStructTwo{Field: "value3"}

	ch := topic.Subscribe()
	filteredCh := FilterChan(ch, func(s testStructOne) bool { return s.Field == "value1" })

	topic.Publish(msgOne, msgTwo, msgThree)

	messages := readAllFromChannel[testStructOne](filteredCh, 5*time.Millisecond)

	assert.Len(t, messages, 1)

	msg := messages[0]
	assert.IsType(t, testStructOne{}, msg)
	assert.Equal(t, "value1", msg.Field)
}

func TestSubscribeWithFilter(t *testing.T) {
	t.Parallel()
	topic := NewTopic()

	msgOne := testStructOne{Field: "value1"}
	msgTwo := testStructOne{Field: "value2"}
	msgThree := testStructTwo{Field: "value3"}

	ch := SubscribeWithFilter(topic, func(s testStructOne) bool { return s.Field == "value1" })

	topic.Publish(msgOne, msgTwo, msgThree)

	msg := <-ch
	assert.IsType(t, testStructOne{}, msg)
	assert.Equal(t, "value1", msg.Field)
}

func TestMerge(t *testing.T) {
	t.Parallel()
	myMerge := Merge[testStructOne]

	msgOne := testStructOne{Field: "value1"}
	msgTwo := testStructOne{Field: "value2"}

	chOne := make(chan any)
	chTwo := make(chan any)
	mergedCh := myMerge(chOne, chTwo)

	chOne <- msgOne
	chTwo <- msgTwo

	messages := readAllFromChannel[testStructOne](mergedCh, 5*time.Millisecond)

	require.Len(t, messages, 2)
	assert.Equal(t, "value1", messages[0].Field)
	assert.Equal(t, "value2", messages[1].Field)

	close(chOne)
	close(chTwo)

	select {
	case _, ok := <-mergedCh:
		assert.False(t, ok, "expected merged channel to be closed")
	case <-time.After(100 * time.Millisecond):
		t.Errorf("timeout waiting for merged channel to close")
	}
}

func TestMerge_SkipMismatchedType(t *testing.T) {
	t.Parallel()
	ch1 := make(chan any, 2)
	merged := Merge[string](ch1)

	ch1 <- "msg1"
	ch1 <- 123 // Should be skipped

	received := readAllFromChannel(merged, 10*time.Millisecond)
	assert.Equal(t, []string{"msg1"}, received)
}

func TestCastChan(t *testing.T) {
	t.Parallel()
	ch := make(chan any, 2)
	castCh := CastChan[testStructOne](ch)

	ch <- testStructOne{Field: "value1"}
	ch <- testStructTwo{Field: "value2"}
	close(ch)

	messages := readAllFromChannel[testStructOne](castCh, 50*time.Millisecond)

	require.Len(t, messages, 1)
	assert.Equal(t, "value1", messages[0].Field)
}

// TestApplyChan_BasicFunctionality tests basic transformation functionality.
func TestApplyChan_BasicFunctionality(t *testing.T) {
	t.Parallel()
	input := make(chan int, 3)

	// Transform int to string
	output := ApplyChan(input, func(i int) (string, error) {
		return strconv.Itoa(i), nil
	})

	// Send test data
	input <- 1
	input <- 2
	input <- 3
	close(input)

	// Collect results
	results := readAllFromChannel(output, 10*time.Millisecond)

	expected := []string{"1", "2", "3"}
	assert.Equal(t, expected, results)
}

// TestApplyChan_ErrorHandling tests that errors are handled properly.
func TestApplyChan_ErrorHandling(t *testing.T) {
	t.Parallel()
	input := make(chan int, 5)

	// Transform function that errors on even numbers
	output := ApplyChan(input, func(i int) (string, error) {
		if i%2 == 0 {
			return "", errors.New("even number error")
		}
		return fmt.Sprintf("odd-%d", i), nil
	})

	// Send test data (mix of odd and even)
	input <- 1
	input <- 2 // should be skipped due to error
	input <- 3
	input <- 4 // should be skipped due to error
	input <- 5
	close(input)

	// Collect results
	results := readAllFromChannel(output, 10*time.Millisecond)

	expected := []string{"odd-1", "odd-3", "odd-5"}
	assert.Equal(t, expected, results)
}

// TestApplyChan_EmptyChannel tests behavior with empty input channel.
func TestApplyChan_EmptyChannel(t *testing.T) {
	t.Parallel()
	input := make(chan int)

	output := ApplyChan(input, func(i int) (string, error) {
		return strconv.Itoa(i), nil
	})

	// Close input immediately
	close(input)

	// Should get no results
	results := readAllFromChannel(output, 10*time.Millisecond)

	assert.Empty(t, results)
}

// TestApplyChan_ChannelCapacity tests that output channel has same capacity as input.
func TestApplyChan_ChannelCapacity(t *testing.T) {
	t.Parallel()
	input := make(chan int, 5)

	output := ApplyChan(input, func(i int) (string, error) {
		return strconv.Itoa(i), nil
	})

	// Check capacity
	assert.Equal(t, cap(input), cap(output))

	close(input)
}

// TestApplyChan_UnbufferedChannel tests with unbuffered channels.
// An unbuffered output cannot hold a message: the transform delivers only to a
// receiver that is already waiting, and otherwise drops, by design.
func TestApplyChan_UnbufferedChannel_DropsWhenNoReceiverIsWaiting(t *testing.T) {
	t.Parallel()
	input := make(chan int)
	output, metrics := ApplyChanWithMetrics(input, func(i int) (string, error) {
		return strconv.Itoa(i), nil
	}, nil)

	input <- 42 // returns once the transform goroutine has taken the value

	// Nobody has received yet, so the only possible outcome is a drop.
	require.Eventually(t, func() bool { return metrics.GetDropped() == 1 }, hangTimeout, time.Millisecond)
	close(input)

	_, open := <-output
	assert.False(t, open, "the dropped message is never delivered")
}

func TestApplyChan_UnbufferedChannel_DeliversToAWaitingReceiver(t *testing.T) {
	t.Parallel()
	input := make(chan int)
	output := ApplyChan(input, func(i int) (string, error) {
		return strconv.Itoa(i), nil
	})

	received := make(chan string, 1)
	go func() { received <- <-output }()

	// The receiver may not be waiting yet, in which case that message is
	// dropped, so keep offering until one is delivered.
	deadline := time.After(hangTimeout)
	for {
		select {
		case got := <-received:
			assert.Equal(t, "42", got)
			close(input)
			return
		case <-deadline:
			require.FailNow(t, "no message was delivered to the waiting receiver")
		case input <- 42:
		}
	}
}

// TestApplyChan_RaceConditions tests for race conditions with concurrent access.
func TestApplyChan_RaceConditions(t *testing.T) {
	t.Parallel()
	const numGoroutines = 10
	const messagesPerGoroutine = 100

	input := make(chan int, numGoroutines*messagesPerGoroutine)

	output := ApplyChan(input, func(i int) (string, error) {
		// Simulate some work
		time.Sleep(time.Microsecond)
		return fmt.Sprintf("processed-%d", i), nil
	})

	var wg sync.WaitGroup

	// Start multiple goroutines sending data
	for g := range numGoroutines {
		wg.Add(1)
		go func(goroutineID int) {
			defer wg.Done()
			for i := range messagesPerGoroutine {
				input <- goroutineID*messagesPerGoroutine + i
			}
		}(g)
	}

	// Close input after all goroutines finish
	go func() {
		wg.Wait()
		close(input)
	}()

	// Collect all results
	results := readAllFromChannel(output, 100*time.Millisecond)

	// Should receive all messages (no errors in this test)
	expectedCount := numGoroutines * messagesPerGoroutine
	assert.Len(t, results, expectedCount)

	// Verify all results have correct format
	for _, result := range results {
		assert.Regexp(t, "^processed-[0-9]+$", result)
	}
}

// TestApplyChan_FullOutputChannel tests behavior when output channel buffer is full.
func TestApplyChan_FullOutputChannel(t *testing.T) {
	t.Parallel()
	input := make(chan int, 10)

	// Use small buffer for output to test full channel behavior
	output := ApplyChan(input, func(i int) (string, error) {
		return strconv.Itoa(i), nil
	})

	// Fill input with more data than output buffer can hold
	for i := range 20 {
		input <- i
	}
	close(input)

	// Don't read from output immediately to let it fill up
	time.Sleep(5 * time.Millisecond)

	// Now read results - some messages might be dropped due to full buffer
	results := readAllFromChannel(output, 20*time.Millisecond)

	// Should get some results, but possibly not all due to non-blocking send
	assert.NotEmpty(t, results)

	// All received results should be valid
	for _, result := range results {
		_, err := strconv.Atoi(result)
		assert.NoError(t, err)
	}
}

// TestApplyChan_TypeTransformation tests transformation between different types.
func TestApplyChan_TypeTransformation(t *testing.T) {
	t.Parallel()
	input := make(chan testStructOne, 3)

	// Transform struct to string
	output := ApplyChan(input, func(s testStructOne) (string, error) {
		return "field:" + s.Field, nil
	})

	// Send test data
	input <- testStructOne{Field: "test1"}
	input <- testStructOne{Field: "test2"}
	input <- testStructOne{Field: "test3"}
	close(input)

	// Collect results
	results := readAllFromChannel(output, 10*time.Millisecond)

	expected := []string{"field:test1", "field:test2", "field:test3"}
	assert.Equal(t, expected, results)
}

func TestApplyChanWithMetrics_DroppedEvents(t *testing.T) {
	t.Parallel()
	input := make(chan int, 2) // the output buffer is the same size
	output, metrics := ApplyChanWithMetrics(input, func(i int) (int, error) { return i, nil }, nil)

	// With nobody reading, exactly two messages fit and the other four are dropped.
	for i := range 6 {
		input <- i
	}
	close(input)

	require.NotNil(t, metrics, "metrics are created when the caller passes nil")
	require.Eventually(t, func() bool { return metrics.GetDropped() == 4 }, hangTimeout, time.Millisecond)
	assert.Equal(t, []int{0, 1}, readAllFromChannel(output, hangTimeout))
	assert.Zero(t, metrics.GetFiltered())
}

func TestApplyChanWithMetrics_UsesTheMetricsItIsGiven(t *testing.T) {
	t.Parallel()
	given := &DropMetrics{}
	input := make(chan int)
	close(input)

	_, returned := ApplyChanWithMetrics(input, func(i int) (int, error) { return i, nil }, given)

	assert.Same(t, given, returned)
}

func TestApplyChanWithMetrics_FilteredEvents(t *testing.T) {
	t.Parallel()
	input := make(chan int, 10)

	metrics := &DropMetrics{}
	output, _ := ApplyChanWithMetrics(input, func(i int) (int, error) {
		if i%2 == 0 {
			return i, nil
		}
		return 0, errors.New("odd number filtered")
	}, metrics)

	// Send mix of even and odd numbers
	for i := range 10 {
		input <- i
	}
	close(input)

	// Collect results
	var results []int
	for v := range output {
		results = append(results, v)
	}

	// Should have filtered 5 odd numbers
	assert.Equal(t, uint64(5), metrics.GetFiltered())

	// Should have 5 even numbers
	assert.Len(t, results, 5)
}

func TestDropMetrics_Concurrent(t *testing.T) {
	t.Parallel()
	metrics := &DropMetrics{}

	var wg sync.WaitGroup
	for range 100 {
		wg.Go(func() {
			for range 100 {
				metrics.IncrementDropped()
				metrics.IncrementFiltered()
			}
		})
	}
	wg.Wait()

	assert.Equal(t, uint64(10000), metrics.GetDropped())
	assert.Equal(t, uint64(10000), metrics.GetFiltered())
}

func TestFilterChan_DropsMessagesTheFilterRejects(t *testing.T) {
	t.Parallel()
	input := make(chan any, 6)
	for _, v := range []int{1, 2, 3, 4, 5} {
		input <- v
	}
	input <- "not an int"
	close(input)

	got := readAllFromChannel(FilterChan(input, func(i int) bool { return i%2 == 1 }), hangTimeout)

	assert.Equal(t, []int{1, 3, 5}, got)
}

func TestMerge_Capacity(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		inputs []int // capacity of each input channel
		want   int
	}{
		"no inputs":                    {nil, 0},
		"one unbuffered counts as one": {[]int{0}, 1},
		"buffered capacities add up":   {[]int{3, 2}, 5},
		"unbuffered adds one each":     {[]int{0, 0, 0}, 3},
		"mixed":                        {[]int{3, 0, 2}, 6},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			inputs := make([]<-chan any, len(tc.inputs))
			for i, size := range tc.inputs {
				inputs[i] = make(chan any, size)
			}

			assert.Equal(t, tc.want, cap(Merge[any](inputs...)))
		})
	}
}

func TestMerge_NoInputsClosesImmediately(t *testing.T) {
	t.Parallel()

	_, open := <-Merge[any]()

	assert.False(t, open)
}

// A closed input is dropped from the merge; the others keep flowing, and the
// output closes only when every input has closed.
// A closed input is dropped from the merge; the others keep flowing, and the
// output closes only when every input has closed. Which ready case reflect.Select
// picks is random, so repeat until a wrong removal or an early exit would show.
func TestMerge_ClosedInputIsRemovedAndTheOthersKeepFlowing(t *testing.T) {
	t.Parallel()

	for range 40 {
		first, second, third := make(chan any), make(chan any), make(chan any)
		merged := Merge[string](first, second, third)

		close(first)
		for _, ch := range []chan any{second, third} {
			select {
			case ch <- "flowing":
			case <-time.After(hangTimeout):
				require.FailNow(t, "a closed input stopped the remaining inputs being merged")
			}
		}
		assert.ElementsMatch(t, []string{"flowing", "flowing"}, receiveN(t, merged, 2))

		close(second)
		close(third)
		_, open := <-merged
		require.False(t, open, "the output closes once every input has closed")
	}
}

func TestMerge_DropsWhenTheOutputIsFull(t *testing.T) {
	t.Parallel()
	input := make(chan any)
	idle := make(chan any, 4)
	merged := Merge[int](input, idle) // capacity 1 + 4 = 5, and nobody reads yet

	// A send on an unbuffered channel completes only when the merge goroutine
	// receives it, which it does after finishing the previous message. So when
	// the final send returns, messages 0 to 7 are all handled: five fit and
	// three were dropped. The final message is a string, which Merge skips
	// whether or not there is room, so nothing is in flight that a reader could
	// make room for.
	for i := range 8 {
		input <- i
	}
	input <- "sentinel"
	close(input)
	close(idle)

	assert.Equal(t, []int{0, 1, 2, 3, 4}, readAllFromChannel(merged, hangTimeout))
}
