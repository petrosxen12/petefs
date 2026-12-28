// Command bench runs small filesystem workloads and prints one CSV row for each.
//
//	go run ./bench -dir /tmp/petefs_mount -label petefs -metrics http://localhost:2223/metrics
//
// Times cover write()/read()/open()/close() as seen by the caller. Nothing is
// fsynced, so writes end in the host page cache, both on PeteFS and natively.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const chunk = 128 << 10 // the largest write PeteFS receives in one FUSE request

var (
	dir     = flag.String("dir", "", "directory to test (required)")
	label   = flag.String("label", "native", "value of the label column")
	metrics = flag.String("metrics", "", "PeteFS metrics URL, for write amplification")
	block   = flag.String("block", "", "block device name such as nvme0n1, for physical bytes written")
	rate    = flag.Float64("rate", 0, "instead of the suite, append at this many MB/s ...")
	seconds = flag.Int("seconds", 60, "... for this long")
)

func main() {
	flag.Parse()
	if *dir == "" {
		log.Fatal("-dir is required")
	}
	data := make([]byte, chunk)
	rand.New(rand.NewSource(1)).Read(data)
	if *rate > 0 {
		paced(data)
		return
	}
	fmt.Println("label,workload,ops,mb,seconds,mb_per_s,ops_per_s,p50_us,p99_us,max_us,write_amp,disk_mb")
	for _, mb := range []int{1, 10, 50} {
		run(fmt.Sprintf("seq-write-%dMB", mb), mb<<20, func() []time.Duration {
			f := create(fmt.Sprintf("seq%d.bin", mb))
			lat := writeSeq(f, data, mb<<20)
			check(f.Close())
			return lat
		})
	}

	f := create("rand.bin")
	writeSeq(f, data, 10<<20)
	rng := rand.New(rand.NewSource(2))
	run("rand-write-4KB-in-10MB", 1000*4096, func() []time.Duration {
		return timed(1000, func(int) {
			_, err := f.WriteAt(data[:4096], int64(rng.Intn(10<<20/4096))*4096)
			check(err)
		})
	})
	check(f.Close())

	run("create-1000x4KB", 1000*4096, func() []time.Duration {
		return timed(1000, func(i int) {
			f := create(fmt.Sprintf("small%d.txt", i))
			_, err := f.Write(data[:4096])
			check(err)
			check(f.Close())
		})
	})

	// PeteFS serves reads from its own memory. Natively, the first pass comes from
	// the disk (cache dropped) and the second from the page cache.
	passes := []string{"seq-read-50MB"}
	if strings.HasPrefix(*label, "native") {
		passes = []string{"seq-read-50MB-cold", "seq-read-50MB-cached"}
	}
	for _, name := range passes {
		f := open("seq50.bin")
		if strings.HasSuffix(name, "cold") {
			check(f.Sync())
			const dontNeed = 4 // POSIX_FADV_DONTNEED
			syscall.Syscall6(syscall.SYS_FADVISE64, f.Fd(), 0, 0, dontNeed, 0, 0)
		}
		buf := make([]byte, chunk)
		run(name, 50<<20, func() []time.Duration {
			return timed(50<<20/chunk, func(int) {
				_, err := io.ReadFull(f, buf)
				check(err)
			})
		})
		f.Close()
	}
}

// paced appends one chunk at a fixed rate, like a service writing a log. It never
// skips a write, so a slow filesystem falls behind.
func paced(data []byte) {
	f := create("paced-" + *label + ".bin")
	every := time.Duration(float64(chunk) / (*rate * (1 << 20)) * float64(time.Second))
	start := time.Now()
	n := 0
	for ; time.Since(start) < time.Duration(*seconds)*time.Second; n++ {
		time.Sleep(time.Until(start.Add(time.Duration(n) * every)))
		_, err := f.Write(data)
		check(err)
	}
	took := time.Since(start)
	check(f.Close())
	fmt.Printf("%s: wrote %.1f MB in %.1fs, wanted %.1f MB\n", *label,
		float64(n*chunk)/(1<<20), took.Seconds(), *rate*float64(*seconds))
}

func run(name string, bytes int, work func() []time.Duration) {
	syscall.Sync()
	user0, stored0, disk0 := counter("petefs_write_bytes_total"), counter("petefs_storage_bytes_total"), diskMB()
	start := time.Now()
	lat := work()
	took := time.Since(start).Seconds()
	user, stored := counter("petefs_write_bytes_total")-user0, counter("petefs_storage_bytes_total")-stored0
	syscall.Sync()
	amp := ""
	if user > 0 {
		amp = fmt.Sprintf("%.1f", stored/user)
	}
	slices.Sort(lat)
	us := func(q float64) float64 { return float64(lat[int(q*float64(len(lat)-1))].Nanoseconds()) / 1000 }
	mb := float64(bytes) / (1 << 20)
	fmt.Printf("%s,%s,%d,%.1f,%.4f,%.1f,%.0f,%.1f,%.1f,%.1f,%s,%.1f\n", *label, name, len(lat), mb, took,
		mb/took, float64(len(lat))/took, us(0.5), us(0.99), us(1), amp, diskMB()-disk0)
}

func timed(n int, op func(i int)) []time.Duration {
	lat := make([]time.Duration, n)
	for i := range lat {
		start := time.Now()
		op(i)
		lat[i] = time.Since(start)
	}
	return lat
}

func writeSeq(f *os.File, data []byte, size int) []time.Duration {
	return timed(size/len(data), func(int) { _, err := f.Write(data); check(err) })
}

func create(name string) *os.File {
	f, err := os.OpenFile(filepath.Join(*dir, name), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o644)
	check(err)
	return f
}

// open also looks in the extension directory, where PeteFS puts new files.
func open(name string) *os.File {
	f, err := os.Open(filepath.Join(*dir, name))
	if err != nil {
		f, err = os.Open(filepath.Join(*dir, strings.TrimPrefix(filepath.Ext(name), "."), name))
	}
	check(err)
	return f
}

// counter sums a Prometheus counter over its labels. PeteFS only writes to
// storage in memory mode, so no operation filter is needed.
func counter(name string) (total float64) {
	if *metrics == "" {
		return 0
	}
	resp, err := http.Get(*metrics)
	check(err)
	defer resp.Body.Close()
	for sc := bufio.NewScanner(resp.Body); sc.Scan(); {
		if line := sc.Text(); strings.HasPrefix(line, name+"{") {
			v, err := strconv.ParseFloat(line[strings.LastIndex(line, " ")+1:], 64)
			check(err)
			total += v
		}
	}
	return total
}

// diskMB is everything written to the block device, by any process.
func diskMB() float64 {
	if *block == "" {
		return 0
	}
	b, err := os.ReadFile("/sys/block/" + *block + "/stat")
	check(err)
	sectors, err := strconv.ParseFloat(strings.Fields(string(b))[6], 64)
	check(err)
	return sectors * 512 / (1 << 20)
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
