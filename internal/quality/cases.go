// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package quality

import (
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"strings"
)

// builder makes a listing. Its choices are pseudorandom and always the same.
type builder struct {
	*rand.Rand
	files []File
	seen  map[string]bool
}

// add adds a file that the listing does not yet have.
func (b *builder) add(want string, size int64, format string, args ...any) {
	f := File{Path: fmt.Sprintf(format, args...), Size: size + b.Int64N(size/4+1), Want: want}
	if !b.seen[f.Path] {
		b.seen[f.Path] = true
		b.files = append(b.files, f)
	}
}

func (b *builder) from(alphabet string, n int) string {
	s := make([]byte, n)
	for i := range s {
		s[i] = alphabet[b.IntN(len(alphabet))]
	}
	return string(s)
}

func (b *builder) hex(n int) string { return b.from("0123456789abcdef", n) }

func (b *builder) uuid() string {
	return b.hex(8) + "-" + b.hex(4) + "-4" + b.hex(3) + "-a" + b.hex(3) + "-" + b.hex(12)
}

func (b *builder) ulid() string { return "01J" + b.from("0123456789ABCDEFGHJKMNPQRSTVWXYZ", 23) }

func pick[T any](b *builder, list []T) T { return list[b.IntN(len(list))] }

func words(s string) []string { return strings.Fields(s) }

var plain = words(`amber basil cedar delta ember fable gamma hazel indigo jasper karma lotus
	maple north olive pearl quartz raven slate tulip umber violet willow xenon yarrow zephyr
	anchor beacon copper dagger falcon garnet harbor ivory jungle kettle lantern meadow
	needle orchid pepper quiver ribbon saddle temple urchin velvet walnut`)

// name is a file name such as a person types.
func (b *builder) name() string {
	parts := []string{pick(b, plain)}
	for range b.IntN(3) {
		parts = append(parts, pick(b, plain))
	}
	return strings.Join(parts, pick(b, []string{"-", "_", " ", ""}))
}

// checkpoints is one training run's tree, as Hugging Face Trainer writes it.
func (b *builder) checkpoints(run string, steps int) {
	for i := range steps {
		dir := fmt.Sprintf("runs/%s/checkpoint-%d", run, 500*(i+1))
		for s := range 4 {
			b.add("weights", 4<<30, "%s/model-%05d-of-00004.safetensors", dir, s+1)
		}
		for r := range 8 {
			b.add("rng", 15<<10, "%s/rng_state_%d.pth", dir, r)
		}
		b.add("optimizer", 8<<30, "%s/optimizer.pt", dir)
		for _, f := range words("config.json scheduler.pt trainer_state.json training_args.bin tokenizer.json model.safetensors.index.json") {
			b.add(f, 4<<10, "%s/%s", dir, f)
		}
	}
}

var reports = words(`align_raw align_stats align_summary cover_raw cover_stats cover_summary depth_raw
	depth_stats depth_summary frag_raw frag_stats frag_summary gc_raw gc_stats gc_summary insert_raw
	insert_stats insert_summary map_raw map_stats map_summary qual_raw qual_stats qual_summary`)

func (b *builder) reports(folders int) {
	for range folders {
		sample := "sample-" + b.from("bcdfghjklmnpqrstvwxz", 12)
		for _, r := range reports {
			b.add("sample reports", 1<<10, "data/%s/qc/%s.txt", sample, r)
		}
	}
}

// Cases returns the labeled listings. The labels say what a person would call
// one kind of file; they were written before any score was read, and a label
// is changed only where it is wrong, never because discovery misses it.
func Cases() []Case {
	var cases []Case
	add := func(name string, build func(b *builder)) {
		h := fnv.New64a()
		_, _ = h.Write([]byte(name))
		b := &builder{Rand: rand.New(rand.NewPCG(h.Sum64(), 2026)), seen: map[string]bool{}}
		build(b)
		cases = append(cases, Case{name, b.files})
	}

	// Data lakes and tables.
	add("hive_parquet", func(b *builder) {
		for d := range 28 {
			for h := range 24 {
				for p := range 6 {
					b.add("part", 64<<20, "warehouse/events/dt=2026-02-%02d/hour=%02d/part-%05d.snappy.parquet", d+1, h, p)
				}
				b.add("success", 1, "warehouse/events/dt=2026-02-%02d/hour=%02d/_SUCCESS", d+1, h)
			}
		}
	})
	add("iceberg_tables", func(b *builder) {
		for _, table := range words("orders events users sessions invoices") {
			for i := range 600 {
				b.add("data", 32<<20, "wh/db/%s/data/dt=2026-%02d-%02d/%05d-%d-%s-%05d.parquet", table, b.IntN(12)+1, b.IntN(28)+1, i, b.IntN(100), b.uuid(), b.IntN(9)+1)
			}
			for i := range 80 {
				b.add("metadata json", 4<<10, "wh/db/%s/metadata/%05d-%s.metadata.json", table, i, b.uuid())
				b.add("snapshot", 4<<10, "wh/db/%s/metadata/snap-%d-1-%s.avro", table, b.Int64(), b.uuid())
				b.add("manifest", 4<<10, "wh/db/%s/metadata/%s-m%d.avro", table, b.uuid(), b.IntN(4))
			}
		}
	})
	add("delta_tables", func(b *builder) {
		for _, table := range words("bronze/raw_orders silver/orders gold/revenue_daily") {
			for v := range 300 {
				b.add("commit", 2<<10, "%s/_delta_log/%020d.json", table, v)
				if v%10 == 0 {
					b.add("checkpoint", 20<<10, "%s/_delta_log/%020d.checkpoint.parquet", table, v)
				}
			}
			for i := range 900 {
				b.add("data", 32<<20, "%s/part-%05d-%s-c000.snappy.parquet", table, i%200, b.uuid())
			}
		}
	})
	add("warehouse_mixed_table_names", func(b *builder) {
		for _, table := range []string{"orders", "raw_events_v2", "crm-contacts", "dim.customer", "2025_backfill", "stgPayments"} {
			for d := range 40 {
				for p := range 3 {
					b.add("data", 8<<20, "lake/%s/day=2026-%02d-%02d/part-%d.parquet", table, d/28+1, d%28+1, p)
				}
			}
		}
	})

	// Logs and events.
	add("cloudtrail", func(b *builder) {
		for _, account := range words("123456789012 210987654321 555566667777") {
			for _, region := range words("us-east-1 us-west-2 eu-west-1 ap-south-1") {
				for d := range 56 {
					for range 8 {
						m, day := d/28+1, d%28+1
						b.add("log", 20<<10, "AWSLogs/%s/CloudTrail/%s/2026/%02d/%02d/%s_CloudTrail_%s_2026%02d%02dT%02d%02dZ_%s.json.gz", account, region, m, day, account, region, m, day, b.IntN(24), b.IntN(60), b.from("abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ0123456789", 16))
					}
				}
			}
		}
	})
	add("firehose", func(b *builder) {
		for d := range 28 {
			for h := range 24 {
				for range 4 {
					b.add("batch", 4<<20, "events/2026/06/%02d/%02d/clicks-1-2026-06-%02d-%02d-%02d-%02d-%s.gz", d+1, h, d+1, h, b.IntN(60), b.IntN(60), b.uuid())
				}
			}
		}
	})
	add("airflow_logs", func(b *builder) {
		for _, dag := range words("etl_orders sync_crm ml_train billing cleanup") {
			for d := range 28 {
				for _, task := range words("extract transform load notify") {
					for a := range 1 + b.IntN(3) {
						b.add("attempt", 4<<10, "logs/dag_id=%s/run_id=scheduled__2026-02-%02dT00:00:00+00:00/task_id=%s/attempt=%d.log", dag, d+1, task, a+1)
					}
				}
			}
		}
	})
	add("host_logs", func(b *builder) {
		for _, host := range words("web-1 web-2 web-3 api-1 api-2 worker-a worker-b") {
			for _, log := range words("access error app") {
				for d := range 30 {
					b.add(log+" rotated", 4<<10, "%s/nginx/%s.log-202606%02d.gz", host, log, d+1)
				}
				b.add(log+" current", 4<<10, "%s/nginx/%s.log", host, log)
			}
		}
	})
	add("kubernetes_pod_logs", func(b *builder) {
		for _, app := range words("checkout-api search-indexer web cart-worker") {
			for range 12 {
				pod := fmt.Sprintf("prod_%s-%s-%s_%s", app, b.from("bcdfghjklmnpqrstvwxz2456789", 10), b.from("bcdfghjklmnpqrstvwxz2456789", 5), b.uuid())
				for i := range 6 {
					b.add("rotated", 10<<20, "pods/%s/app/0.log.202606%02d-%02d%02d%02d.gz", pod, i+1, b.IntN(24), b.IntN(60), b.IntN(60))
				}
				b.add("current", 1<<20, "pods/%s/app/0.log", pod)
			}
		}
	})

	// Machine learning and science.
	add("checkpoints_plain_run_names", func(b *builder) {
		for _, run := range words("alpha bravo charlie delta echo") {
			b.checkpoints(run, 40)
		}
	})
	add("checkpoints_mixed_run_names", func(b *builder) {
		for _, run := range words("llama-7b-lr3e-4 llama-7b-lr1e-4 qwen-ft-v2 baseline ablation_nodrop") {
			b.checkpoints(run, 40)
		}
	})
	add("checkpoints_many_runs", func(b *builder) {
		for _, model := range words("llama-7b qwen2 mistral_7b Phi3") {
			for _, kind := range words("ft base abl") {
				for _, lr := range words("1e-4 3e-4 1e-5") {
					b.checkpoints(model+"-"+kind+"-lr"+lr, 12)
				}
			}
		}
	})
	add("image_dataset", func(b *builder) {
		for _, split := range words("train val test") {
			for _, class := range words("cat dog horse bird truck") {
				for i := range 150 {
					b.add("image", 100<<10, "dataset/%s/%s/%06d.jpg", split, class, i)
				}
			}
			b.add("labels", 1<<20, "dataset/%s/labels.csv", split)
		}
	})
	add("dicom_studies", func(b *builder) {
		for p := range 40 {
			for s := range 4 {
				uid := b.IntN(900000000) + 100000000
				for i := range 20 + b.IntN(40) {
					b.add("slice", 512<<10, "study/PAT%03d/SER%02d/1.2.840.113619.2.55.3.%d.%d.dcm", p, s+1, uid, i+1)
				}
			}
		}
	})
	add("sample_reports", func(b *builder) { b.reports(200) })
	add("sample_reports_past_the_sample", func(b *builder) { b.reports(4000) })
	add("zarr_array", func(b *builder) {
		for _, v := range words("temperature pressure humidity wind_u wind_v") {
			for t := range 12 {
				for y := range 6 {
					for x := range 6 {
						b.add("chunk", 1<<20, "climate.zarr/%s/%d.%d.%d", v, t, y, x)
					}
				}
			}
			b.add("array metadata", 1<<10, "climate.zarr/%s/.zarray", v)
			b.add("attributes", 1<<10, "climate.zarr/%s/.zattrs", v)
		}
	})

	// Backups and databases.
	add("postgres_backup", func(b *builder) {
		for s := range 1500 {
			b.add("wal", 8<<20, "pg/wal/16-1/00000001%08X/00000001%08X%08X-%s.zst", s/256, s/256, s%256, b.hex(40))
		}
		for d := range 14 {
			for i := range 150 {
				b.add("relation", 1<<20, "pg/backup/202611%02d-020000F/pg_data/base/16384/%d.zst", d+1, 16384+i*7)
			}
			b.add("backup manifest", 40<<10, "pg/backup/202611%02d-020000F/backup.manifest", d+1)
		}
	})
	add("nightly_dumps", func(b *builder) {
		for _, db := range words("billing crm inventory auth") {
			for d := range 90 {
				stamp := fmt.Sprintf("2026-%02d-%02d", d/30+1, d%30%28+1)
				b.add("dump", 200<<20, "dumps/%s/%s_%s_%02d00.sql.gz", db, db, stamp, d%30/28*12)
				b.add("checksum", 100, "dumps/%s/%s_%s_%02d00.sql.gz.sha256", db, db, stamp, d%30/28*12)
			}
		}
	})
	add("restic_repository", func(b *builder) {
		for range 3000 {
			h := b.hex(64)
			b.add("data pack", 16<<20, "restic/data/%s/%s", h[:2], h)
		}
		for range 120 {
			b.add("index", 1<<20, "restic/index/%s", b.hex(64))
			b.add("snapshot", 300, "restic/snapshots/%s", b.hex(64))
		}
		b.add("", 155, "restic/config")
	})
	add("cassandra_sstables", func(b *builder) {
		for _, table := range words("users orders carts") {
			dir := table + "-" + b.hex(32)
			for g := range 80 {
				for _, c := range words("Data.db Index.db Filter.db Statistics.db Summary.db TOC.txt CompressionInfo.db") {
					b.add(c, 1<<20, "cassandra/shop/%s/nb-%d-big-%s", dir, g+1, c)
				}
			}
		}
	})
	add("prometheus_blocks", func(b *builder) {
		for range 120 {
			id := b.ulid()
			for c := range 1 + b.IntN(4) {
				b.add("chunk", 256<<20, "tsdb/%s/chunks/%06d", id, c+1)
			}
			for _, f := range words("index meta.json tombstones") {
				b.add(f, 1<<20, "tsdb/%s/%s", id, f)
			}
		}
	})

	// Packages, builds and source.
	add("maven_repository", func(b *builder) {
		for range 60 {
			group, artifact := pick(b, plain)+"/"+pick(b, plain), pick(b, plain)+"-"+pick(b, plain)
			for v := range 6 {
				version := fmt.Sprintf("%d.%d.%d", b.IntN(4)+1, v, b.IntN(20))
				for _, ext := range words("jar pom jar.sha1 pom.sha1") {
					b.add(ext, 100<<10, "m2/com/%s/%s/%s/%s-%s.%s", group, artifact, version, artifact, version, ext)
				}
			}
		}
	})
	add("npm_cache", func(b *builder) {
		for range 2500 {
			h := b.hex(128)
			b.add("content", 50<<10, "_cacache/content-v2/sha512/%s/%s/%s", h[:2], h[2:4], h[4:])
			h = b.hex(64)
			b.add("index", 2<<10, "_cacache/index-v5/%s/%s/%s", h[:2], h[2:4], h[4:])
		}
	})
	add("docker_registry", func(b *builder) {
		for range 1500 {
			h := b.hex(64)
			b.add("blob", 20<<20, "docker/registry/v2/blobs/sha256/%s/%s/data", h[:2], h)
		}
		for _, repo := range words("web api worker-base tools/migrate") {
			for range 60 {
				b.add("layer link", 71, "docker/registry/v2/repositories/%s/_layers/sha256/%s/link", repo, b.hex(64))
			}
		}
	})
	add("ci_artifacts", func(b *builder) {
		for n := range 150 {
			for _, os := range words("linux darwin windows") {
				b.add("binary", 30<<20, "ci/builds/%d/%s-amd64/app.tar.gz", 4100+n, os)
			}
			b.add("junit", 200<<10, "ci/builds/%d/junit.xml", 4100+n)
			b.add("log", 2<<20, "ci/builds/%d/build.log", 4100+n)
		}
	})
	add("source_tree", func(b *builder) {
		for range 700 {
			dir := pick(b, plain)
			for range b.IntN(3) {
				dir += "/" + pick(b, plain)
			}
			b.add("", 4<<10, "src/%s/%s_%s.%s", dir, pick(b, plain), pick(b, plain), pick(b, words("go go go ts py md yaml sh")))
		}
	})

	// Media and personal files.
	add("photo_library", func(b *builder) {
		for y := range 8 {
			for _, album := range []string{"Paris trip", "Summer", "Birthday Dan", "Hike"} {
				dir := fmt.Sprintf("Photos/%d/%d-%02d %s", 2018+y, 2018+y, b.IntN(12)+1, album)
				first := b.IntN(8000)
				for i := range 50 {
					b.add("jpeg", 5<<20, "%s/IMG_%04d.JPG", dir, first+i)
					if i%3 == 0 {
						b.add("raw", 25<<20, "%s/IMG_%04d.CR2", dir, first+i)
					}
				}
			}
		}
	})
	add("music_library", func(b *builder) {
		for range 70 {
			artist, album := b.name(), b.name()
			for t := range 8 + b.IntN(6) {
				b.add("track", 30<<20, "Music/%s/%s/%02d - %s.flac", artist, album, t+1, b.name())
			}
			b.add("cover", 200<<10, "Music/%s/%s/cover.jpg", artist, album)
		}
	})
	add("video_hls", func(b *builder) {
		for range 60 {
			id := b.from("abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ0123456789", 11)
			for _, q := range words("360p 720p 1080p") {
				for s := range 12 {
					b.add("segment", 2<<20, "vod/%s/%s/seg_%05d.ts", id, q, s)
				}
				b.add("rendition playlist", 1<<10, "vod/%s/%s/index.m3u8", id, q)
			}
			b.add("master playlist", 1<<10, "vod/%s/master.m3u8", id)
		}
	})
	add("map_tiles", func(b *builder) {
		for z := 8; z < 12; z++ {
			for x := range 30 {
				for y := range 20 {
					b.add("tile", 20<<10, "tiles/%d/%d/%d.png", z, 100*(z-7)+x, 60*(z-7)+y)
				}
			}
		}
	})
	add("tenant_uploads", func(b *builder) {
		for range 200 {
			tenant := b.uuid()
			for range 3 + b.IntN(20) {
				id := b.ulid()
				b.add("upload", 2<<20, "tenants/%s/uploads/%s/%s.%s", tenant, id, b.name(), pick(b, words("pdf png docx xlsx jpg")))
				b.add("thumbnail", 8<<10, "tenants/%s/thumbs/%s.webp", tenant, id)
			}
		}
	})
	add("wordpress_uploads", func(b *builder) {
		for m := range 24 {
			for range 15 {
				name := strings.ReplaceAll(b.name(), " ", "-")
				dir := fmt.Sprintf("wp-content/uploads/%d/%02d", 2024+m/12, m%12+1)
				b.add("original", 1<<20, "%s/%s.jpg", dir, name)
				for _, size := range words("150x150 300x200 1024x683") {
					b.add("resized", 50<<10, "%s/%s-%s.jpg", dir, name, size)
				}
			}
		}
	})
	add("downloads_folder", func(b *builder) {
		for range 250 {
			b.add("", 1<<20, "Downloads/%s.%s", b.name(), pick(b, words("pdf zip dmg png csv docx mp4 epub")))
		}
	})
	add("shared_drive", func(b *builder) {
		for range 500 {
			b.add("", 300<<10, "Shared/%s/%s/%s.%s", pick(b, words("Finance HR Legal Sales Product")), b.name(), b.name(), pick(b, words("docx xlsx pptx pdf")))
		}
	})
	add("invoices_in_a_mess", func(b *builder) {
		for m := range 36 {
			for i := range 10 {
				b.add("invoice", 80<<10, "Documents/invoices/%d/INV-%05d.pdf", 2023+m/12, 1000+m*10+i)
			}
		}
		for range 120 {
			b.add("", 200<<10, "Documents/%s/%s.%s", b.name(), b.name(), pick(b, words("docx pdf txt")))
		}
	})
	return cases
}
