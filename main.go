package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
		outputDir  string
		outputName string
		rateLimit  string
		inputFile  string
	)
//TODO: add the flag -B to download in background 
//TODO: add --mirror the functionality to mirror complete website
//TODO: Partion the code into module for good practice 
//TODO: improve the progress bar
//TODO: add --conver-links()
//TODO: --reject or -R()
//TODO: --exclude or -X()
//TODO: Proper error handling
//TODO: recursive download for mirror website
//TODO: link following parsing of HTML/CSS for mirroring
func main() {

	flag.StringVar(&outputDir, "P", ".", "Directory to save the downloaded file(s)")
	flag.StringVar(&outputName, "O", "", "Save file under a different name (only for single file download)")
	flag.StringVar(&rateLimit, "rate-limit", "", "Limit the download speed (e.g., 100k, 1M)")
	flag.StringVar(&inputFile, "i", "", "File containing list of URLs to download")
	flag.Parse()

	if inputFile != "" {
		err := downloadMultipleFiles(inputFile, outputDir, rateLimit)
		if err != nil {
			fmt.Printf("Error downloading files: %v\n", err)
			os.Exit(1)
		}
	} else if flag.NArg() == 1 {
		url := flag.Arg(0)
		err := downloadFile(url, outputDir, outputName, rateLimit)
		if err != nil {
			fmt.Printf("Error downloading file: %v\n", err)
			os.Exit(1)
		}
	} else {
		fmt.Println("Usage: go run . [flags] <url> or go run . -i=<input_file>")
		flag.PrintDefaults()
		os.Exit(1)
	}
}

func downloadMultipleFiles(inputFile, outputDir, rateLimit string) error {
	file, err := os.Open(inputFile)
	if err != nil {
		return fmt.Errorf("error opening input file: %v", err)
	}
	defer file.Close()

	var urls []string
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		urls = append(urls, scanner.Text())
	}

	if err := scanner.Err(); err != nil {
		return fmt.Errorf("error reading input file: %v", err)
	}

	fmt.Printf("Found %d URLs to download\n", len(urls))

	var wg sync.WaitGroup
	errors := make(chan error, len(urls))
	sizes := make([]int64, len(urls))

	for i, url := range urls {
		wg.Add(1)
		go func(i int, url string) {
			defer wg.Done()
			size, err := downloadFileAsync(url, outputDir, "", rateLimit)
			if err != nil {
				errors <- fmt.Errorf("error downloading %s: %v", url, err)
				return
			}
			sizes[i] = size
			fmt.Printf("finished %s\n", filepath.Base(url))
		}(i, url)
	}

	wg.Wait()
	close(errors)

	if len(errors) > 0 {
		for err := range errors {
			fmt.Println(err)
		}
		return fmt.Errorf("some downloads failed")
	}

	fmt.Printf("content size: %v\n", sizes)
	fmt.Printf("Download finished: %v\n", urls)

	return nil
}

func downloadFileAsync(url, outputDir, outputName, rateLimit string) (int64, error) {
	client := &http.Client{}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return 0, fmt.Errorf("error creating request: %v", err)
	}

	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/91.0.4472.124 Safari/537.36")

	resp, err := client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("error making GET request: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("server returned non-OK status: %s", resp.Status)
	}

	if outputName == "" {
		outputName = filepath.Base(url)
	}

	filePath := filepath.Join(outputDir, outputName)
	out, err := os.Create(filePath)
	if err != nil {
		return 0, fmt.Errorf("error creating output file: %v", err)
	}
	defer out.Close()

	size := resp.ContentLength

	rateLimitValue, err := parseRateLimit(rateLimit)
	if err != nil {
		return 0, fmt.Errorf("error parsing rate limit: %v", err)
	}

	var limiter *RateLimiter
	if rateLimitValue > 0 {
		limiter = NewRateLimiter(rateLimitValue)
	}

	progress := &Progress{total: size, startTime: time.Now()}
	bufferedReader := NewBufferedReader(resp.Body, limiter, progress)
	written, err := io.Copy(out, bufferedReader)
	if err != nil {
		return 0, fmt.Errorf("error copying data: %v", err)
	}

	return written, nil
}

func parseRateLimit(rateLimit string) (float64, error) {
	if rateLimit == "" {
		return 0, nil
	}

	unit := strings.ToLower(rateLimit[len(rateLimit)-1:])
	value, err := strconv.ParseFloat(rateLimit[:len(rateLimit)-1], 64)
	if err != nil {
		return 0, err
	}

	switch unit {
	case "k":
		return value * 1024, nil
	case "m":
		return value * 1024 * 1024, nil
	default:
		return 0, fmt.Errorf("invalid rate limit unit: %s", unit)
	}
}

type RateLimiter struct {
	rate       float64 // bytes per second
	bucketSize float64
	tokens     float64
	lastRefill time.Time
}

func NewRateLimiter(rate float64) *RateLimiter {
	return &RateLimiter{
		rate:       rate,
		bucketSize: rate,
		tokens:     rate,
		lastRefill: time.Now(),
	}
}

func (rl *RateLimiter) Wait(n int) {
	rl.refill()
	if float64(n) > rl.tokens {
		time.Sleep(time.Duration((float64(n) - rl.tokens) / rl.rate * float64(time.Second)))
	}
	rl.tokens -= float64(n)
}

func (rl *RateLimiter) refill() {
	now := time.Now()
	timePassed := now.Sub(rl.lastRefill)
	rl.tokens += rl.rate * timePassed.Seconds()
	if rl.tokens > rl.bucketSize {
		rl.tokens = rl.bucketSize
	}
	rl.lastRefill = now
}

func downloadFile(url, outputDir, outputName, rateLimit string) error {
	startTime := time.Now()
	fmt.Printf("start at %s\n", startTime.Format("2006-01-02 15:04:05"))

	client := &http.Client{}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return fmt.Errorf("error creating request: %v", err)
	}

	// Set a User-Agent to mimic a web browser
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/91.0.4472.124 Safari/537.36")

	fmt.Println("sending request, awaiting response...")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("error making GET request: %v", err)
	}
	defer resp.Body.Close()

	fmt.Printf("received response: status %s\n", resp.Status)

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("server returned non-OK status: %s", resp.Status)
	}

	if outputName == "" {
		outputName = filepath.Base(url)
	}

	filePath := filepath.Join(outputDir, outputName)
	out, err := os.Create(filePath)
	if err != nil {
		return fmt.Errorf("error creating output file: %v", err)
	}
	defer out.Close()

	size := resp.ContentLength
	fmt.Printf("content size: %d [~%.2fMB]\n", size, float64(size)/(1024*1024))
	fmt.Printf("saving file to: %s\n", filePath)

	rateLimitValue, err := parseRateLimit(rateLimit)
	if err != nil {
		return fmt.Errorf("error parsing rate limit: %v", err)
	}

	var limiter *RateLimiter
	if rateLimitValue > 0 {
		limiter = NewRateLimiter(rateLimitValue)
		fmt.Printf("Rate limit set to %.2f bytes/second\n", rateLimitValue)
	}

	done := make(chan struct{})
	progress := &Progress{total: size, startTime: time.Now()}
	go showProgress(progress, done)

	bufferedReader := NewBufferedReader(resp.Body, limiter, progress)
	_, err = io.Copy(out, bufferedReader)
	close(done)
	if err != nil {
		return fmt.Errorf("error copying data: %v", err)
	}

	fmt.Print("\n")
	endTime := time.Now()
	fmt.Printf("finished at %s\n", endTime.Format("2006-01-02 15:04:05"))

	return nil
}

type Progress struct {
	total      int64
	downloaded int64
	startTime  time.Time
}

func (p *Progress) Update(n int64) {
	p.downloaded += n
}

func showProgress(progress *Progress, done chan struct{}) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			if progress.total > 0 {
				percentage := float64(progress.downloaded) / float64(progress.total) * 100
				elapsed := time.Since(progress.startTime)
				speed := float64(progress.downloaded) / elapsed.Seconds() / 1024 // KiB/s
				fmt.Printf("\r%.2f%% of %.2fMB | %.2f KiB/s", percentage, float64(progress.total)/(1024*1024), speed)
			} else {
				downloaded := float64(progress.downloaded) / (1024 * 1024) // MB
				elapsed := time.Since(progress.startTime)
				speed := float64(progress.downloaded) / elapsed.Seconds() / 1024 // KiB/s
				fmt.Printf("\r%.2fMB downloaded | %.2f KiB/s", downloaded, speed)
			}
		}
	}
}

type BufferedReader struct {
	reader   io.Reader
	limiter  *RateLimiter
	progress *Progress
	buffer   []byte
}

func NewBufferedReader(reader io.Reader, limiter *RateLimiter, progress *Progress) *BufferedReader {
	return &BufferedReader{
		reader:   reader,
		limiter:  limiter,
		progress: progress,
		buffer:   make([]byte, 32*1024), // 32 KB buffer
	}
}

func (br *BufferedReader) Read(p []byte) (int, error) {
	n, err := br.reader.Read(br.buffer[:len(p)])
	if n > 0 {
		if br.limiter != nil {
			br.limiter.Wait(n)
		}
		br.progress.Update(int64(n))
		copy(p, br.buffer[:n])
	}
	return n, err
}
