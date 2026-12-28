// nellie scarica il contenuto di un file .torrent.
//
//	go run ./cmd [-dir cartella] file.torrent
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ShawQQ/nellie/internal/client"
)

func main() {
	dir := flag.String("dir", "downloads", "cartella in cui salvare i file")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "uso: nellie [-dir cartella] file.torrent")
		os.Exit(2)
	}
	if err := run(flag.Arg(0), *dir); err != nil {
		fmt.Fprintln(os.Stderr, "errore:", err)
		os.Exit(1)
	}
}

func run(path, dir string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	c := client.NewClient(client.ClientConfig{DownloadDir: dir, Protocol: client.ProtocolTCP})
	defer c.Close()

	// parsing del .torrent e avvio: tracker, peer, handshake, pezzi e disco sono gestiti dal client
	t, err := c.Add(path)
	if err != nil {
		return err
	}
	s := t.Stat()
	fmt.Printf("torrent:   %s\n: %x\ndimensione: %d byte\n", s.Name, s.Total)

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	lastErr := ""
	for running := true; running; {
		select {
		case <-ticker.C:
			s = t.Stat()
			printProgress(s)
			if s.Err != nil && s.Err.Error() != lastErr { //problemi temporanei, il client riprova da solo
				lastErr = s.Err.Error()
				fmt.Println("avviso:", lastErr)
			}
		case <-t.Done():
			running = false
		case <-ctx.Done():
			stop() //un secondo Ctrl+C termina subito il processo
			fmt.Println("interruzione in corso...")
			// chiusura del torrent: ferma il download e avvisa il tracker
			if err := c.Remove(t.InfoHash); err != nil {
				return err
			}
			running = false
		}
	}

	printProgress(t.Stat())
	err = t.Wait(context.Background())
	if err != nil {
		return err
	}
	fmt.Println("download completato in", dir)
	return nil
}

func printProgress(s client.TorrentStat) {
	percent := 0.0
	if s.Total > 0 {
		percent = float64(s.Downloaded) / float64(s.Total) * 100
	}
	slog.Info("Update torrent status", "state", s.State, "percent", percent, "downloaded", s.Downloaded, "total", s.Total)
	fmt.Printf("[%s] %.1f%% (%d/%d byte)\n", s.State, percent, s.Downloaded, s.Total)
}
