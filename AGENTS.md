# AGENTS.md

WordPress の代替となる CMS を Go で作る。設計は `docs/` の構想書が正なので、作業に関わる節を先に読む。構想書は、章と大きい節ごとのファイルに分けてあり（6.5 は `docs/06.05-blocks.md` など）、`docs/README.md` に、節とファイルの対応の表がある。節は、節番号（`6.5.2` など）で参照する。

## 構想書の扱い

- 構想書の 6.12（未決定）の項目の番号は、ほかの節や issue・PR から参照するので、変えない。項目は最後に足す（決まった項目の書き方は、6.12 の初め）。
- 並行した PR が、どちらも 6.12 に項目を足したときは、後にマージする側が、`main` に合わせ直すときに、自分の足した項目を、`main` の最後の番号の続きに振り直し、その PR の中の、振り直した項目を指す参照（構想書の「6.12の<番号>」、AGENTS.md の「6.12 の <番号>」、6.12 の中の「（<番号>）」）も直す。マージ済みの番号は変えない。

## 開発シェル

- `nix develop` で入る（direnv を使うなら、最初に一度 `direnv allow`）。
- Ada/SPARK の核（構想書の 3.6）を、ビルドし、証明し、テストするときは、`nix develop .#core` で入る。既定のシェルの道具に、GNAT 15・gprbuild・GNATprove・z3・cvc5 が加わる（GNAT は、PATH の最後に置くので、cgo の C コンパイラーは、既定のシェルと同じ gcc のまま。既定のシェルは、変わらない）。核に触れない作業は、既定のシェルでよい。
- ツールの版は flake で決まる（Go のマイナー版は `flake.nix`、それ以外は `flake.lock`）。CI も `nix develop -c` で同じ版を使う。
- 外部のサードパーティの Go のモジュールは使わない（依存の数え方と例外は、構想書の 1.2）。モジュールを足す前には、`golang.org/x/...` も、そのたびに、理由を添えてメンテナーに確かめる（一度認められたモジュールがあっても、ほかのモジュールは改めて確かめる）。

## よく使うコマンド

開発シェルの中で、リポジトリの直下で実行する。CI（`.github/workflows/ci.yml`）も同じ確認をする。

- `go build ./...`・`go vet ./...`・`go test -race -timeout 20m ./...`：`go test` は、1つのパッケージを、既定で10分で打ち切る。デーモンを通すテストのパッケージが、CI では、その大半を使うので、`-timeout 20m` を付ける。
- `golangci-lint run`：リンター。設定は `.golangci.yml`（規則のことは「規約」）
- `golangci-lint config verify`：`.golangci.yml` を変えたとき（`run` は未知の項目を黙って無視する）
- `golangci-lint fmt`：整形（gofmt・goimports）
- `go mod tidy`
- `CGO_ENABLED=0 go build ./...`・`CGO_ENABLED=0 go test ./...`：リポジトリのすべてが cgo なしでビルドでき、テストが通ること（CI の `build without cgo`・`test without cgo`）
- `GOOS=darwin GOARCH=arm64 go vet ./...`・`GOOS=windows GOARCH=amd64 go vet ./...`：Linux のほかの OS だけのファイル（`cmd/whiteroom/terminal_other.go`・`internal/dbserver/peer_other.go`・`internal/dbserver/space_other.go` など。デーモンは Linux だけで動き、`peer_linux.go`・`space_linux.go` の代わりに、これらが入る）と、テストのファイルが、その OS でコンパイルできること（CI の `vet for darwin`・`vet for windows`。その OS では、テストは動かさない）

`flake.nix` や `flake.lock` を変えたら、`nix fmt` と `nix flake check --all-systems` も実行する。

Ada/SPARK の核（`internal/logdb/core`。構想書の 3.6）のコマンドは、`nix develop .#core` の中で、リポジトリの直下で実行する。CI の `core` ジョブは、証明のほか（ビルド・vet・2つのテスト）を動かし、証明は、`prove` ジョブが動かす。

- `sh internal/logdb/core/build.sh`：gprbuild で `ada/lib/libwrcore.a` を作り、`ld -r --whole-archive` で、1つのオブジェクト `internal/logdb/core/wrcore_linux_<GOARCH>.syso` にする（何も変えていなければ約3秒。きれいな状態からは約10秒。どのディレクトリからでもよい。スイッチを変えると、作り直す〔`gprbuild -s`〕。`GOARCH` が、ホストのもの〔`GOHOSTARCH`〕と違えば、断る。ほかのアーキテクチャーの `.syso` は、構想書の 6.12 の 297）。Ada を直したら、テストの前に毎回動かす（古い .syso は、`TestFresh` が断り、`build.sh` を名指す）。
- `systemd-run --user --scope -p MemoryMax=12G gnatprove -j0 -P internal/logdb/core/ada/core.gpr`：証明。前の結果を `ada/obj/` に残し、変わったユニットと、それを使うユニットだけを証明し直す（1つのユニットを直している間は、`-u <ファイル>` で、そのユニットだけ）。すべてを、はじめから証明する（`-f`）のは、CI の `prove` ジョブだけで、手元では動かさない（`prove` ジョブは、ubuntu-latest で、はじめから約20分〔`-j0`。検査4,875個。2026-12-02。遅いランナーに当たると、57分かかったこともある〕。開発のマシンでは、`-j1` が36分を超えても終わらなかった）。手元の増分は、何も変えずに、証明の直後は約10秒（ユニットを直して戻した後は約31秒）、1つのユニットの本体を変えると約34〜43秒（検査4,856個のときの測り。2026-12-02）で、仕様を変えると、それを使うユニットも証明し直す（`Core.Write_Order` の仕様を変えると約74秒。検査4,875個。2026-12-02）。設定は、project ファイルの `Proof_Switches`（`--level=2 --prover=cvc5,z3`。時間でなく、step の上限を使うので、マシンの負荷と `-j` で結果が変わらない。未証明の検査と警告は、エラー）。手元でも、設定は弱めない（CI と結果が分かれる）。未証明の検査を残さず、`pragma Annotate` や `pragma Assume` で正当化もしない（`gnat.adc` の `pragma SPARK_Mode (On)` で、SPARK の外と書いたユニットのほかは、すべて証明の対象になり、`TestSource` が、`pragma Annotate`・`pragma Assume` が無いことと、SPARK の外のファイルの一覧を確かめる）。証明が重くなったときの注意は、構想書の 3.6 の「証明」の「証明を書くときに分かったこと」。
- `go test -race -tags whiteroom_core ./internal/logdb/core`（約9秒）・`go test -race -tags whiteroom_core -run Core ./internal/logdb`（核と Go のエンジンを比べるテスト。名前に `Core` を含める。核で動くエンジンの行列と、Go のエンジンとの比べも入る。約90秒）・`go vet -tags whiteroom_core ./internal/logdb/...`：核を使うテストは、タグ `whiteroom_core` が要る。タグ無しの `go build ./...`・`go test ./...` は、核に触れず（`go test ./internal/logdb/core` は `[no test files]`）、`golangci-lint run` は、タグ有りのファイルも見る（`run.build-tags`）。

保存の層（構想書の 3.5・3.6）の長いテストとベンチマークは、CI では動かさない。

- `WHITEROOM_LONG_TESTS=1`：`internal/logdb`・`internal/store`・`internal/dbclient` の、クラッシュ・強制終了・失敗の差し込みの行列と、差分テスト（`TestDifferential`）を長くする。`internal/store` のテストは、プロセスの中のデーモンを通すので、遅い。開発のマシン（16の CPU）で、`-race` なしで、3つを一緒に動かして約8.2分かかる（`internal/store` が約8.1分、`internal/dbclient` が約72秒、`internal/logdb` が約104秒。`internal/logdb` だけなら約70秒。2026-12-01）。`go test` の既定の上限（10分）に近いので、`-timeout 120m` を付けて動かす。
- `WHITEROOM_BENCH`：保存の層のベンチマーク（開発のマシンで約2時間）。動かし方は、構想書の 3.5 の「ベンチマークの条件」。ストアは、テストのプロセスの中のデーモンに、`net.Pipe` で繋ぐ（ソケットのファイルではない）。
- `WHITEROOM_DAEMON_BENCH=<結果のディレクトリ> go test -count=1 -v -run '^TestBenchmarks$' -timeout 0 ./internal/dbclient`：DB のデーモン（テストのプロセスの中。ソケットのファイルで繋ぐ）の速さのベンチマーク（`Get`・`Update`・`Scan`・オブジェクトと原本・`Backup`・`Verify`・デーモンを止めて始める時間）。開発のマシンで約23秒。`-race` は付けず（付けると、失敗する）、`TMPDIR` を実際のディスクの、短いパスに置く（ソケットのパスは107バイトまで）。結果のディレクトリに、`results.md`・`raw.jsonl` を書く。
- `WHITEROOM_LONG_TESTS=1 go test -count=1 -timeout 120m -tags whiteroom_core -run Core ./internal/logdb`（`nix develop .#core` の中）：核と Go のエンジンを比べるテストの長い版（`TestCoreDecideMatrix`・`TestCoreDecideCrashImages`・`TestCoreSalvageMatrix`。傷の数と、クラッシュの像の数が増える。核で動くエンジンの行列〔`TestCore*Matrix`〕も、クラッシュの数が増える）。`-race` なし。開発のマシンで約3分（191秒。2026-12-02）。
- `go test -run '^$' -bench . -benchmem -benchtime=1s -count=3 -tags whiteroom_core ./internal/logdb/core`・`go test -run '^$' -bench ScanSegment -benchmem -benchtime=1s -count=3 -tags whiteroom_core ./internal/logdb`（`nix develop .#core` の中）：核のベンチマーク（cgo の呼び出し・CRC-32C と `hash/crc32`・枠と本体の復号・`decide` の事象・修復の走査と Go の読み・書く順の指示の呼び出し〔`BenchmarkWrite*`〕）。開発のマシンで約1分。`-race` は付けない。測った値は、構想書の 3.6 の「測った値」。
- dm-log-writes（電源断の記録）：`nix build -L .#dmlog` で、記録と確かめを、仮想マシンの中で動かす（root は要らず、KVM が要る。開発のマシンで約10分。ワークロードは、プロセスの中のデーモンを通す）。実機での記録（root が要る）と、記録の確かめ（`WHITEROOM_DMLOG`）の動かし方は、構想書の 3.5 の「テスト」。

WordPress の PHP との突き合わせのテスト（構想書の 6.10.5 の「テスト」）も、CI では動かさない。WordPress 7.1.4 のファイルを、リポジトリの外のディレクトリ（`<dir>`）に置いて環境変数で渡し、開発シェルの PHP で動かす。WordPress のファイル（GPL）とその出力は、リポジトリに入れない。

- `WHITEROOM_WP_PARSER`：`class-wp-block-parser.php`・`class-wp-block-parser-block.php`・`class-wp-block-parser-frame.php` を置き、`WHITEROOM_WP_PARSER=<dir> go test -count=1 -v -run '^TestWordPress' ./internal/wpblock` で動かす。
- `WHITEROOM_WP_FORMATTING`：`formatting.php`・`shortcodes.php`・`class-wp-embed.php` を置き、`WHITEROOM_WP_FORMATTING=<dir> go test -count=1 -v -run '^TestWordPress' ./internal/wpformat` で動かす。
- ファイルは、`gh api -H 'Accept: application/vnd.github.raw' 'repos/WordPress/wordpress-develop/contents/src/wp-includes/<ファイル名>?ref=7.1.4' > <dir>/<ファイル名>` か、`curl -fsSL -o <dir>/<ファイル名> https://raw.githubusercontent.com/WordPress/wordpress-develop/7.1.4/src/wp-includes/<ファイル名>` で取る。

ファズテストの探索（`-fuzz`）も、CI では動かさない。手で動かし（例：`go test ./internal/wpimport -run '^$' -fuzz '^FuzzBody$' -fuzztime 60s`）、見つかった入力のコーパス（`testdata/fuzz`）は、リポジトリに入れない。核との比べのファズ（`FuzzCore*`。11本。`FuzzCoreWrite` は、書く側の比べ）は、`nix develop .#core` の中で、タグを付けて、1本ずつ動かす（`go test -tags whiteroom_core ./internal/logdb -run '^$' -fuzz '^FuzzCoreHead$' -fuzztime 5m -fuzzminimizetime 5s`。11本で約55分。`systemd-run --user --scope -p MemoryMax=12G` の中で）。

ビルド（構想書の 4.3 の「メモリ」）と保存の操作（構想書の 6.12 の 150）のベンチマークも、CI では動かさない。

- `WHITEROOM_BUILD_BENCH=<結果のディレクトリ> go test -count=1 -run '^TestBenchmarks$' -timeout 0 ./internal/build`：開発のマシンで約75秒（Linux だけ）。段階ごとのヒーププロファイルも書く。`GOGC`・`GOMEMLIMIT`・`GODEBUG` は、ビルドのプロセスに渡り、`results.md` に残る。
- `WHITEROOM_EDIT_BENCH=<結果のディレクトリ> go test -count=1 -v -run '^TestBenchmarks$' -timeout 0 ./internal/edit`：開発のマシンで約216秒。`WHITEROOM_EDIT_BENCH_POSTS=0,1000` で、試す件数を決められる（約10秒）。ストアは、テストのプロセスの中のデーモンに、ソケットのファイルで繋ぐので、`TMPDIR` は、短いパスにする（ソケットのパスは107バイトまで）。
- どちらも、`-race` は付けず（付けると、失敗する）、`TMPDIR` を実際のディスクに置く。結果のディレクトリに、`results.md`・`raw.jsonl` を書く。

見本のサイト（`internal/build/testdata/site/`）をブラウザーで見るには、`go run ./cmd/whiteroom build -theme internal/theme/testdata/example -out <dir>/out -cache <dir>/cache internal/build/testdata/site` でビルドしてから、`go run ./cmd/whiteroom serve public <dir>/out` として、`http://127.0.0.1:8080/` を開く（Ctrl-C で止める）。`<dir>` はリポジトリの外にする（`-out`・`-cache` を省くと、見本のサイトの中の `out/`・`cache/` に書く）。

保存先から動かして、管理のAPIを呼ぶには、DB のデーモン `whiteroom-db`（Linux だけで動く）と管理のサーバー `whiteroom serve admin` を、リポジトリの外の `<dir>` で、次のとおりに動かす（構想書の 9.4 の例と同じ流れ）。データのディレクトリを開くのは、デーモンだけで、`whiteroom` は、ソケットで繋ぐ。`<sock>` は、デーモンが `writer.sock` と `reader.sock`（と、書き手のロックの `writer.lock`）を作るディレクトリで、あらかじめ作っておく（`mkdir -m 0700 <sock>`）。ソケットのパスは107バイトまでなので、長い `<dir>` の下ではなく、リポジトリの外の短いパスにする（例：`$XDG_RUNTIME_DIR/whiteroom`）。

- 設定：2つの実行ファイルは、1つの設定ファイル（`-config`）を読める。`<dir>/config.yaml` に、`data: data`・`db: <sock>`・`site: <リポジトリ>/internal/build/testdata/site`・`theme: <リポジトリ>/internal/theme/testdata/example`・`out: out`・`cache: cache`・`tmp: tmp` を書く（パスは、このファイルのディレクトリからの相対か、絶対。`<リポジトリ>` は、このリポジトリの絶対パス）。以下の `-config <dir>/config.yaml` の代わりに、括弧の中のフラグでも渡せる（パスは、リポジトリの直下から）。
- `go run ./cmd/whiteroom-db init -config <dir>/config.yaml`（`-data <dir>/data`）：データのディレクトリ `<dir>/data` を作る。
- `go run ./cmd/whiteroom-db serve -config <dir>/config.yaml`（`-data <dir>/data -db <sock>`）：デーモンを動かす。別の端末で動かし、Ctrl-C で止める（管理のサーバーを止めてから）。標準エラーに、ログと、鎖の頭の行が出る。
- `go run ./cmd/whiteroom init -config <dir>/config.yaml -login admin -name Admin -email admin@example.com internal/build/testdata/site`（`-db <sock> -login admin -name Admin -email admin@example.com -theme internal/theme/testdata/example internal/build/testdata/site`）：最初の管理者を作り、見本のサイトを取り込む。パスワードは、端末の促しに、2回打つ（コマンドの行には書かない）。
- `go run ./cmd/whiteroom serve admin -config <dir>/config.yaml`（`-db <sock> -out <dir>/out -cache <dir>/cache -tmp <dir>/tmp -theme internal/theme/testdata/example internal/build/testdata/site`）：待ち受けは、既定の `127.0.0.1:8081` で、起動のビルドが `<dir>/out` に公開する。デーモンに2秒で届かなければ、起動に失敗する。起動の行のオリジン（`http://127.0.0.1:8081`）を `Origin` に書いて、API を `curl` で呼ぶ（`curl -c <dir>/cookies.txt -H 'Origin: http://127.0.0.1:8081' -H 'Content-Type: application/json' --data-binary @<dir>/login.json http://127.0.0.1:8081/api/session` でログインし、`-b <dir>/cookies.txt` で `http://127.0.0.1:8081/api/builds` などを読む。`login.json` は、権限 0600 のファイルに `{"login": "admin", "password": "…"}` と書く）。ポートが使用中なら `-addr 127.0.0.1:<ポート>`（`Origin` も合わせる）。Ctrl-C で止める。
- 別の端末で、`go run ./cmd/whiteroom serve public <dir>/out` として、`http://127.0.0.1:8080/` を開く。

`-out`・`-cache`・`-tmp` を省くと、見本のサイトの中の `out/`・`cache/`・`tmp/` に書く（上の段落と同じ）。`whiteroom backup` のコピー先は、デーモンのデータのディレクトリの外にする（コマンドは、そのディレクトリを知らないので、中のコピー先を断らない）。コピーは、デーモンを動かす前に、`go run ./cmd/whiteroom-db check -data <コピー>` で、何も変えずに確かめる（デーモンが開くと、切れかけの末尾を、コピーから切る。構想書の 9.4 の「`whiteroom backup`」）。API の呼び方は構想書の 9.7、ソケットで待ち受ける形（`-socket` と `-origin`、`curl --unix-socket`）と、同じことを設定ファイル（`-config`）で書く形は、9.4 の「例」と「設定の例」。

## パッケージの置き場所

- パッケージは `internal/` の下に置く。コマンドは2つで、`whiteroom` は `cmd/whiteroom`（`init`・`build`・`rollback`・`serve public`・`serve admin`・`backup`・`doctor`・`recover`・`accept-loss`・`account` で、構想書の 9.4）、DB のデーモン `whiteroom-db` は `cmd/whiteroom-db`（`serve`・`init`・`compact`・`gc`・`check`・`accept-break`・`repair` で、構想書の 3.6 と 9.4）。`whiteroom` は、エンジン（`internal/logdb`）なしでビルドできる（`go list -deps ./cmd/whiteroom` に、`internal/logdb` も `internal/dbserver` も出ない。`internal/logdb/vfs` は出てよい）。役割は、それぞれのパッケージの doc コメントにある。主なものと、その構想書の節は、次のとおり。
- コンテンツモデルと検証は `internal/content`（6.1〜6.7・6.9。保存の操作とアカウントの操作が作る ID の `IDSource` も）。テーマ（5.4）の設定ファイルと翻訳ファイルの型・読み込み・検証も、コンテンツの検証が使うので、ここに置く（テーマのディレクトリを読み、テンプレートを実行するのは `internal/theme`）。
- 文中装飾とブロックの HTML と、見た目の CSS は `internal/render`（6.5・6.8）、`html`・`legacy` ブロックのサニタイズは `internal/sanitize`（6.5.4）、公開する画像と派生ファイルは `internal/imaging`（6.6.2）。
- 静的ビルドとリリースは `internal/build`（4.3・4.4）、サイトのディレクトリは `internal/sitedir`（4.3）、公開用の内蔵サーバーは `internal/serve`（9.5）、ビルドと保存の操作が同じコードで確かめる、エンティティをまたぐ検証とパスの計画は `internal/siteplan`（6.7・6.6.8）。
- 保存の操作と公開の操作は `internal/edit`（6.7）、保存先からのビルドは `internal/publish`（4.4）、保存先（Content Store）は `internal/store`（3.4。データのディレクトリは開かず、デーモンに `internal/dbclient` で繋ぐ）、そのエンジンは `internal/logdb`（3.5）。エンジンを開くのは、DB のデーモン（`cmd/whiteroom-db` と `internal/dbserver`）だけで、ほかのパッケージの本番のコードは、`internal/logdb` も `internal/dbserver` も import しない（depguard の規則 `to-engine`）。デーモンのために、エンジンに足したのは、読むだけの `Tx.ScanAfter`（途中のキーから続けて読む。3.5・3.6）と、デーモンの修復が使う `Salvage` と `Apply`（壊れた保存先を、何も変えずに読み、読めるものを、新しい世代に書く。3.5 の「保守モード」）。核のために、エンジンに足したのは、書く道を DB ごとに差し替える、パッケージの中だけの口（`Options` の公開しない欄 `driver` と、`DB` の欄 `drv` と、`writeDriver`。`driver.go`。テストだけが使う）と、止まった後のチェックポイントのやめ方（`db.stopErr`。3.5 の「失敗の扱い」）。
- DB のデーモン（3.6）：プロトコルの符号化と、デーモンと保存先が共有する決まり（表の番号・頭の行・印のイベント・上限）は `internal/dbwire`、デーモンのサーバー（プロセスのないもの）は `internal/dbserver`（`dbwire`・`logdb`・`logdb/vfs`・`unixsock`・`fspath` を import する。プロセスの中でデーモンを動かす、テストの土台は `internal/dbserver/dbtest`）、そのクライアントは `internal/dbclient`（`dbwire` と `logdb/vfs` だけを import する）、Unix ドメインソケットは `internal/unixsock`、2つの実行ファイルが共有する設定ファイル（9.4）の読み手は `internal/configfile`（`internal/content` を import しない。デーモンは、コンテンツのモデルを知らないため）。他のパッケージのテストが保存先を開く土台は `internal/store/storetest`（テストだけ）。import の向きは `.golangci.yml` の規則が正。
- 保存先に繋ぐテストは、プロセスの中のデーモンを通す（`internal/store`・`internal/dbclient`・`cmd/whiteroom` のテストは `dbtest` を、ほかのパッケージのテストは `storetest` を使う）。`cmd/whiteroom` の `TestProcesses` だけは、2つの実行ファイルを、実プロセスで動かす。本番のコードは、データのディレクトリを開かない（開くのはデーモンだけ）。
- ログイン履歴とアクティビティログの記録の型・操作の一覧・鎖の頭の行は `internal/audit`（7.4）、記録を足す・読む・確かめる口は保存先（`internal/store`）、頭の書き出し（デーモンの標準エラーへ）はデーモン（`internal/dbserver` の `ExportHeads`）。ログイン履歴の古い記録を消すこと（`whiteroom-db compact`）と、鎖の切れ目と番号の飛びを認めること（`whiteroom-db accept-break`。認めた飛びを、表 `chains` の飛びの行と、デーモンのイベント 0x05 で記す）と、壊れた保存先を直すこと（`whiteroom-db repair`。直すときに失った記録の穴を、表 `chains` の穴の行と、デーモンのイベント 0x04 で記す）も、デーモンの保守（`internal/dbserver`）で、記録を、`audit.Decode` が読むのと同じ形で読み（`dbwire.ReadRecordID`。形は `dbwire` に写してあり、`internal/store` のテストが `audit.Record` との一致を確かめる。`dbwire.RecordShape` は、そのテストだけが使う）、使うのは `log`・`n`・`prev` と、バイト列のハッシュだけで、`internal/audit` は import しない（3.6 の「デーモンが守る規則」）。`audit.Record` に、メンバーを足すときは、`dbwire` の型も足す。鎖の始まりと、認めた切れ目と、穴と、認めた飛びの表 `chains` は、保守（`compact`・`accept-break`・`repair`）だけが書く。保存先に書く本番のコードは、書き込みごとに記録を足す（足さない書き込みは、保存先が断る。7.4）。
- ログインアカウントと権限は `internal/account`（7.3）、管理用のサーバーと管理のAPIは `internal/admin`（9.6・9.7）。パスワードとトークンの平文は、保存先にも、エラーの文にも、応答と記録にも出さず、URL のパスとクエリにも入れない。例外は、セッションのトークンを渡す `Set-Cookie`（ログインと本人のパスワードの変更の200）と、招待（201）と再設定（200）の答えの本文の `token` だけ（7.3 の「保存」・9.6 の「記録」・9.7）。`cmd/whiteroom` のコマンドも、パスワードは標準入力だけから受け取り（端末では、エコーなしで読む）、引数・フラグ・環境変数・設定ファイルでは受け取らず、再設定のトークンを出力しない（9.4 の「秘密」）。
- WordPress からの取り込みは `internal/wpimport`（6.10.5。段階を呼ぶ順と回数は、6.10.5 の「流れ」）。メディアの変換（`Media`）は、原本を、サイトのディレクトリの `files/` に書く（ほかの変換は、Go の値を返すだけ。6.10.5 の「メディア」）。
- Ada/SPARK の核（3.6）：束縛は `internal/logdb/core`（cgo のファイルは `//go:build linux && cgo && whiteroom_core`。`build.sh` が作る `wrcore_linux_<GOARCH>.syso` を、パッケージの一部としてリンクする。`#cgo LDFLAGS` で `.a` を指すと、核を作り直しても、テストの結果が `(cached)` のままになる）、Ada の核は `internal/logdb/core/ada/`（`core.gpr`・`gnat.adc`・`src/`）。テストだけが使い（depguard の規則 `to-core`。`internal/logdb` のテストは import してよい）、本番は、#112 まで Go のエンジン。`cmd/whiteroom` と `cmd/whiteroom-db` の依存に、核は出ない。`internal/logdb/core` に、C とアセンブリのファイルは置かない（cgo が、束縛にコンパイルしてしまう。C が要るなら `ada/` の下）。核の規則：メモリを確保しない。呼び出しが返った後に、Go のメモリへのポインターを持たない。入り口（`core-c_api.adb`・`core-c_api-decide.adb`・`core-c_salvage.adb`・`core-c_write.adb`。SPARK の外）で、引数を、コードで確かめ直す（証明は、呼ぶ側が事前条件を守ることを前提にするので、契約には頼らない）。`adainit` を呼ばず（GNAT のシグナルのハンドラーが、Go のものを置き換える）、libgnat をリンクしない（失敗した検査は、`core-checks` の `__gnat_rcheck_*` が、検査と場所を標準エラーに書いて、`abort` する）。すべてのユニットは、エラボレーションのコードを持たず、状態を持たない。`TestSymbols` が、.syso の未定義のシンボルを、libc の名前の表と照らす。SPARK の外は、C の入り口（`Core.C_API`・`Core.C_API.Decide`・`Core.C_Salvage`・`Core.C_Write`）・`Core.Checks`・`Core.Crc.Tables` だけで、ほかのユニットは、すべて証明する（SPARK の外のファイルを足すときは、`source_test.go` の一覧にも足す）。理由の符号（`Core.Failures.Reason`）は、末尾に足すだけで、並べ替えない（位置が符号。Go の `ReasonXxx` と、文（`(*Failure).Reason`）を、同じ順に足す）。新しい構造体は、`core.h` と、Ada の `wr_abi` の符号と、Go の `abiSizes` に足す（`TestABI` が、大きさと理由の数を比べる）。書く順の指示（構想書の 3.2。3.5 の「書く順の指示」）は、書き手（`Core.Write_Order`。型は `Core.Write_Model`）と、チェックポイント（`Core.Ckpt_Order`）の、別の文脈で、束縛は `write.go`。指示を `vfs` で実行する Go の部分（実行役）は、本番のコードに無く、`internal/logdb` のタグ付きのテストのファイル（`core_write_test.go`。核で動くエンジン）にある。指示・役割・書く中身・フックの種類・結果は、末尾に足すだけ（`core.h` の `WR_I_*`・`WR_R_*`・`WR_W_*`・`WR_P_*`・`WR_O_*` と、束縛の定数は、同じ値（位置が値）で、`TestWriteCodes` が、`write.go` の `writeCodes` と照らし、`core.h` の定義の数も数えるので、新しい符号は、`writeCodes` にも足す。`wr_abi` の 26〜29 が数えるのは、指示の種類・役割・書く中身・フックの種類だけで、結果〔`WR_O_*`〕は数えない。新しい段階は、書き手は `Phase_Kind` の、チェックポイントは `Ckpt_Phase` の、末尾に足す）。文脈の規則：文脈（書き手は 64 語、チェックポイントは 8 語）は、Go が持ち、核が、呼ぶたびに確かめ直す（確かめの語。偽の文脈は断る）。Go は、核が最後に返した文脈を、そのまま渡し（古い文脈は、核に見分けられない）、コミットの途中の呼び出しには、始めの呼び出しと同じ入力とディレクトリの表を渡し、コミットの外は、NULL と 0 を渡す。開くときと `Adopt` の入力は、レコードの有無を、終わりが見出し（64バイト）の先にあることと同じにし、開くときの切る所は、あれば、終わりと同じにして渡す（合わなければ、核が断り、束縛は panic にする）。Go のエンジンが止まったかは、コミットと閉じるときの始めの呼び出しと、チェックポイントの毎回の呼び出しで渡す。書き手の文脈と、チェックポイントの文脈は、別（チェックポイントは、コミットと並んで動く）で、`Writer` は、並行に使えない。
- パッケージの依存の向き（どのパッケージを import してよいか）は、`.golangci.yml` の depguard の規則が正で、`golangci-lint run` が確かめる。向きは規則を直して変え、理由は、規則の `desc` に書く（違反の報告に出る）。
- 作るファイルか、原本を調べた結果が変わる変更をしたら、`internal/imaging/imaging.go` の `processingVersion` を上げる（キャッシュのキーとページの `?v=` に入るので、上げないと、キャッシュの古いファイルが使われる）。
- エンジンのファイルの形を変えるときは `internal/logdb/format.go` の `formatVersion` を、自作の層の表を変えるとき（索引の行が依る `content.SchemaVersion` と要約の項目、アカウントとセッションの行の JSON、監査の記録の JSON（`internal/audit`。7.4）、頭の表、印と、削除・認めた切れ目・穴・認めた飛びのイベント（0x02〜0x05）、鎖の始まりと、認めた切れ目と、穴と、認めた飛びの表 `chains` の行と、失った印の表 `lost` の行を変えるときも）は `internal/dbwire/tables.go` の `dbwire.TableVersion` を上げる（表の更新は `internal/store/logbackend.go` に書く）。プログラムは、`formatVersion` の1つ前の版も読む（見出しだけが版を持ち、形を変えたファイルの復号は、見出しの版で分ける）。テストは、`formatOverride`（`internal/logdb` のテスト）と `logdb.SetFormatVersion`（ほかのパッケージのテスト）で版を上げ、forbidigo の規則が、テストのほかの使用を断る（構想書の 3.5 の「移行・バックアップ・リストアの条件」）。核の書く道を DB ごとに差し替える口（`Options` の公開しない欄 `driver`）も、テストだけが決める（forbidigo の規則 `^logdb\.Options\.driver$`。`Options{driver: …}` と、複合リテラルの欄の名前に書くと、forbidigo は見ないので、`TestDriverNamedOnce` が、本番のソースで、欄の名前が `db.go` の `open` の1か所にしか無いことと、`DB` の欄 `drv` を名指すのが、`db.go` の `open` と `driver.go` の `writer` だけであることと、`Options` と `DB` の複合リテラルが、欄の名前を省かないことを確かめる）。デーモンと保存先が話すプロトコルの版は `internal/dbwire/frame.go` の `dbwire.Version` で、`main` ブランチに入った版のバイトの並びは書き換えず、変えるときは新しい版にする。`main` ブランチに入った版の形と表は書き換えない（その版で書いたファイルを、後の版でも読むため。更新の仕方は、構想書の 3.4 の「表の版」・3.5 の「移行・バックアップ・リストアの条件」・3.6・7.3 の「保存」）。
- 取り込みの ID の作り方を変えるときは `internal/wpimport/id.go` の `idVersion`（文字列の最後の数）を上げる（取り込み直した ID が、本文のブロックの ID も、変わるので、構想書の 6.10.5 の ID の規則も合わせる）。

## 生成するファイル

次のファイルは、`go generate` か、テストの `-update`（`go test ./internal/<パッケージ> -run <テスト> -update` のように、パッケージの後ろに書く）で作り、手で編集しない。作るものが変わる変更をしたら作り直し、差分を確かめる。

- `go generate ./internal/nfc`・`go generate ./internal/yaml`・`go generate ./internal/html`：表とテストのデータを、Unicode の UCD・yaml-test-suite・HTML Standard と html5lib-tests と web-platform-tests から取得して作る（ネットが要る）。HTML Standard の構文解析の変更に追従するときは、構想書の 6.12 の 101。
- `go generate ./internal/logdb/core`：`gentables.go` が、CRC-32C の表 `ada/src/core-crc-tables.adb` を作る。中身が変わらないときは、書き直さない（`TestFresh` が、時刻を比べるため）。
- `go generate ./internal/webp`：開発シェルの libwebp と libvpx のツールで、`testdata/vectors/*.webp` と `vectors.json` を作る。`flake.lock` の更新で、これらのツールの版が変わったら作り直す（新しい版のツールは、違うファイルと期待値を書くことがある）。
- `go generate ./internal/build`：見本のサイト（`internal/build/testdata/site/`。構想書の 6.11）の `files/`（メディアの原本）と `media/`（メディアの文書）を作る。原本は Go の標準ライブラリの書き出しで決まるので、Go の版を上げて変わったら、`internal/build/testdata/out/` も作り直す。ほかの文書は手で書き、6.11 の例のものは、`internal/content/testdata/` の同じ例のファイルの写しなので、例を変えたら両方を変える。
- `internal/theme/testdata/example-out/`：`TestExamplePages` の正解。
- `internal/render/testdata/out/`：`TestGolden` の正解（`internal/render/classes.css` を変えると、`site.css` が変わる）。見本のテーマ（`internal/theme/testdata/example/`）を変えたときは、`internal/theme/testdata/example-out/` と `internal/build/testdata/out/` と `internal/wpimport/testdata/out-blocks/`・`out-classic/`（`render.txt`）の作り直しも要ることがある（`assets/css/style.css` を変えると、`?v=` が変わる。構想書の 5.4.7 と 6.12 の 80 の例の版も合わせる）。構想書の 5.4.9 の例は、見本のテーマのファイルの写しなので、どちらかを変えたら、両方を変える。
- `internal/build/testdata/out/`：`TestSampleSite` の正解で、`cmd/whiteroom`・`internal/serve`・`internal/edit`・`internal/publish` のテストも使う。Go のマイナー版を上げると、ビルドが作る画像の `?v=` が変わり、`manifest.txt` とほとんどのページが変わることがある。そのときも作り直し、それだけが変わったことを確かめる（サイトの CSS・ページの CSS・PDF・テーマの assets は変わらない）。構想書の 6.8 の例は、この出力の写しなので、どちらかを変えたら、両方を変える。
- `internal/wxr/testdata/*.json`：`TestRead` の正解。
- `internal/wpimport/testdata/` の `out/`・`out-blocks/`・`out-classic/`・`out-entries/`：`TestImportSample`・`TestBodies`・`TestClassicBodies`・`TestEntriesSample` の正解。`-run` を付けないと、4つとも書き直す。
- テストの WXR などは手で書き、WordPress の書き出し・応答と、WordPress（と Contact Form 7）のコードの文は写さない（第三者のデータを使わない。仕様から作った第三者のデータの扱いは、構想書の 1.2）。

## 規約

- コードと設定ファイルのコメントは英語で、最小限にする。消すと誤った「修正」を招く箇所にだけ、短い1行で書く。
- Ada のコメントも英語で、最小限にする。スタイルの検査（`-gnatyy`・120桁）と、警告のエラー（`-gnatwa -gnatwe`）を通し、未証明の検査を残さない。
- doc コメントは、名前だけで分からないときだけ書く。公開する識別子のすべてには付けない。
- ドキュメントは日本語で書く。ただしリポジトリの直下の `README.md` は英語で、バッジを除いて150字以内を目安にする。
- コミットは Conventional Commits。type は `feat`・`fix`・`docs`・`refactor`・`test`・`build`・`ci`・`chore` など（`update`・`add` は使わない）。説明と本文は日本語（例：`build: 開発環境の Nix flake を追加`）。
- 機械で確かめられる規約は、`.golangci.yml` の golangci-lint の規則にする（import の向きと外部のモジュールは depguard、テストだけが使う識別子は forbidigo、`go.mod` の行は gomoddirectives）。このモジュールのパッケージを import するパッケージを足すときは、depguard に、そのパッケージの規則を足し、規則 `stdlib-only` から、そのディレクトリを除く（書き方は `.golangci.yml` のコメント）。
- 規則を足すか直したら、`golangci-lint config verify` と `golangci-lint run` を通し、規則ごとに1度わざと破って、落ちることを確かめる（`files` が、どのファイルにも当たらなくても、エラーにならないため）。
- golangci-lint は、linux で、ビルドタグを付けないときにビルドするファイル（と、`run.build-tags` のタグ `whiteroom_core` で入る、核の束縛のファイル）だけを見るので、ほかの OS だけのファイル（`lock_other.go`・`cmd/whiteroom/terminal_other.go`・`internal/dbserver/peer_other.go`・`space_other.go` など。デーモンの `peer_linux.go`・`space_linux.go` は linux で見る）と、タグを付けたときだけ入るファイル（`race_test.go` など）は、どの規則も確かめない。核の束縛のうち、`import "C"` のファイル（`core.go`・`records.go`・`checkpoints.go`・`decide.go`・`salvage.go`）は、見るが、gosec と unused の報告は、golangci-lint が落とす（整数の型の変換と、使われない関数は、規則が確かめないので、核の契約が範囲を決める値だけを変換し、レビューで見る）。
