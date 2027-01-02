package client

//statistiche di un file torrent gestito da un client
type TorrentStat struct {
	Name       string
	State      TorrentState
	Total      uint64
	Downloaded uint64
	Uploaded   uint64
	Err        error
}

func NewTorrentStat(t *Torrent) TorrentStat {
	return TorrentStat{
		Name:       t.Name,
		Total:      t.Total,
		Downloaded: t.downloaded,
		Uploaded:   t.uploaded,
		State:      t.state,
		Err:        t.err,
	}
}
