# AGENTS.md

WordPress の代替となる CMS を Go で作る。設計は `docs/` の構想書を正とするため、作業に関わる節を先に読む。構想書は、章と大きい節ごとのファイルに分けてあり（6.5 は `docs/06.05-blocks.md` など）、`docs/README.md` に、節とファイルの対応の表がある。節は、節番号（`6.5.2` など）で参照する。

エンジン（`internal/logdb`）とコア（`internal/logdb/core`）を触る前に、`internal/logdb/AGENTS.md` と、構想書の 3.5・3.6 を読む。

## 構想書の扱い

- 構想書の 6.12（未決定）の項目の番号は、ほかの節や issue・PR から参照するので、変えない。項目は最後に足す（決まった項目の書き方は、6.12 の初め）。
- 並行した PR が、どちらも 6.12 に項目を足したときは、後にマージする側が、`main` に合わせ直すときに、自分の足した項目を、`main` の最後の番号の続きに振り直し、その PR の中の、振り直した項目を指す参照（構想書の「6.12の<番号>」、AGENTS.md と internal/logdb/AGENTS.md の「6.12 の <番号>」、6.12 の中の「（<番号>）」）も直す。マージ済みの番号は変えない。

## 開発シェル

- `nix develop` で入る（direnv を使うなら、最初に一度 `direnv allow`）。
- Ada/SPARK のコア（構想書の 3.6）を、ビルドし、証明し、テストするときは、`nix develop .#core` で入る。デーモン `whiteroom-db` を、コアを組み込んでビルドし、動かすときも、ここに入る（デーモンの公式ビルドは、コア版エンジン。`internal/logdb/AGENTS.md` の「コマンド」）。コアに触れない作業（タグなしのビルドとテストを含む）は、既定のシェルでよい。
- ツールの版は flake で決まる（Go のマイナー版は `flake.nix`、それ以外は `flake.lock`）。CI も `nix develop -c` で同じ版を使う。
- 外部のサードパーティの Go のモジュールは使わない（依存の数え方と例外は、構想書の 1.2）。モジュールを足す前には、`golang.org/x/...` も、そのたびに、理由を添えてメンテナーに確かめる（一度認められたモジュールがあっても、ほかのモジュールは改めて確かめる）。

## よく使うコマンド

開発シェルの中で、リポジトリの直下で実行する。CI（`.github/workflows/ci.yml`）も同じ確認をする。

- `go build ./...`・`go vet ./...`・`go test -race -timeout 20m ./...`：`go test` は、1つのパッケージを、既定で10分で打ち切る。デーモンを通すテストのパッケージが、CI では、その大半を使うので、`-timeout 20m` を付ける。CI の `go test`（`check` の `test without cgo` と、`race`）には、`WHITEROOM_REQUIRE_SERVERS=1` を渡す。この変数があると、`internal/build` の `TestNginx`・`TestApache` は、nginx・httpd（開発シェルにある）が無いか、使えないとき（root で動くときも）、スキップでなく、失敗する。
- `golangci-lint run`：リンター。設定は `.golangci.yml`（規則のことは「規約」）
- `golangci-lint config verify`：`.golangci.yml` を変えたとき（`run` は未知の項目を黙って無視する）
- `golangci-lint fmt`：整形（gofmt・goimports）
- `go mod tidy`
- `CGO_ENABLED=0 go build ./...`・`CGO_ENABLED=0 go test ./...`：リポジトリのすべてが cgo なしでビルドでき、テストが通ること（CI の `build without cgo`・`test without cgo`）
- `GOOS=darwin GOARCH=arm64 go vet ./...`・`GOOS=windows GOARCH=amd64 go vet ./...`：Linux のほかの OS だけのファイル（`cmd/whiteroom/terminal_other.go`・`internal/dbserver/peer_other.go`・`internal/dbserver/space_other.go` など。デーモンは Linux だけで動き、`peer_linux.go`・`space_linux.go` の代わりに、これらが入る）と、テストファイルが、その OS でコンパイルできること（CI の `vet for darwin`・`vet for windows`。その OS では、テストは動かさない）

`flake.nix` や `flake.lock` を変えたら、`nix fmt` と `nix flake check --all-systems` も実行する。

CI は、ほかに、コアのジョブ（`core`・`core-tests`・`prove` と、aarch64 の `core-arm64`・`core-tests-arm64`）も動かす。`prove` は、別のワークフロー `.github/workflows/prove.yml` にあり、証明の入力が変わったときだけ動く（`internal/logdb/AGENTS.md` の「コマンド」）。`core-tests` は、エンジンを使うパッケージ（`cmd/whiteroom`・`internal/admin`・`internal/edit`・`internal/store` など。一覧は、`.github/workflows/ci.yml` の `CORE_PACKAGES`）を、コアで動かす（手元で同じことをするときは、`internal/logdb/AGENTS.md` の「コマンド」）。

ストレージ層（構想書の 3.5・3.6）の長いテストとベンチマークは、CI では動かさない。

- `WHITEROOM_LONG_TESTS=1`：`internal/logdb`・`internal/store`・`internal/dbclient` の、クラッシュ・強制終了・障害注入のテストマトリクスと、差分テスト（`TestDifferential`）を長くする。`internal/store` のテストは、プロセスの中のデーモンを通すので、遅い。開発のマシン（16の CPU）で、`-race` なしで、3つを一緒に動かして約8.2分かかる（2026-12-01）。`go test` の既定の上限（10分）に近いので、`-timeout 120m` を付けて動かす。
- `WHITEROOM_STORE_BENCH`：ストレージ層のベンチマーク（開発のマシンで約2時間）。動かし方は、`WHITEROOM_STORE_BENCH=<結果のディレクトリ> WHITEROOM_STORE_BENCH_WORK=<作業のディレクトリ> go test -count=1 -run '^TestBenchmarks$' -timeout 0 ./internal/store`（`-race` は付けない。条件は `internal/store/bench_test.go`）。ストアは、テストのプロセスの中のデーモンに、`net.Pipe` で繋ぐ（ソケットファイルではない）。動いたエンジン（`logdb.Engine()`：`go` か `core`）は、`results.md` の初めに残る（ストレージ層のベンチマークの `env.json` にも。`WHITEROOM_EDIT_BENCH`・`WHITEROOM_DAEMON_BENCH` も `results.md` に）。
- `WHITEROOM_STORE_BENCH_LAYERS=<名前,...>`：`WHITEROOM_STORE_BENCH` で測るストレージ層を、名前（`log-inline`・`log-files`・`log-hybrid`）で選ぶ（コンマで分ける。知らない名前は、テストが失敗する。選んだものは、`env.json` の `Vars` と `results.md` の初めに残る。無ければ、3つとも）。
- `WHITEROOM_BENCH_TMPFS=1`：4つのベンチマーク（`WHITEROOM_STORE_BENCH`・`WHITEROOM_DAEMON_BENCH`・下の `WHITEROOM_BUILD_BENCH`・`WHITEROOM_EDIT_BENCH`）は、作業のディレクトリ（`TMPDIR`。ストレージ層のベンチマークは、`WHITEROOM_STORE_BENCH_WORK` があれば、それ）が、tmpfs か ramfs の上にあると、測る前に失敗する。わざとメモリの上で測るときに、これを付ける（`results.md` の作業のディレクトリの行に残り、ストレージ層のベンチマークは `env.json` の `Vars` にも残る）。
- `WHITEROOM_DAEMON_BENCH=<結果のディレクトリ> go test -count=1 -v -run '^TestBenchmarks$' -timeout 0 ./internal/dbclient`：DB デーモン（テストのプロセスの中。ソケットファイルで繋ぐ）の速さのベンチマーク（`Get`・`Update`・`Scan`・オブジェクトと原本・`Backup`・`Verify`・デーモンを止めて始める時間）。開発のマシンで約23秒。`-race` は付けず（付けると、失敗する）、`TMPDIR` を実際のディスクの、短いパスに置く（ソケットのパスは107バイトまで）。結果のディレクトリに、`results.md`・`raw.jsonl` を書く。
- `nix build -L .#release .#release-smoke`：リリースのビルド（静的な `whiteroom-db` と `whiteroom`、`LICENSE` と `THIRD_PARTY_NOTICES` を入れた `whiteroom-<VERSION>-linux-<amd64|arm64>.tar.gz`）と、その実行ファイルをスモークテスト（CI の `release` ジョブ。同じバイトの確かめを含めて、CI で約1分半〔2026-12-16〕）。動かしているアーキテクチャー向けのみ作る（クロスビルドはしない）。同じマシンで同じバイトを作れるかは、`nix build .#whiteroom-db .#whiteroom .#release --rebuild` で確かめ、CI の `release` ジョブも確かめる（別のマシンで同じになるかは、確かめていない）。版は `release/VERSION` で、リリースは、`v<VERSION>` のタグで、`.github/workflows/release.yml` が動く（構想書の 9.4）。

WordPress の PHP との突き合わせのテスト（構想書の 6.10.5）も、CI では動かさない。WordPress 7.1.4 のファイルを、リポジトリの外のディレクトリ（`<dir>`）に置いて環境変数で渡し、開発シェルの PHP で動かす。WordPress のファイル（GPL）とその出力は、リポジトリに入れない。

- `WHITEROOM_WP_PARSER`：`class-wp-block-parser.php`・`class-wp-block-parser-block.php`・`class-wp-block-parser-frame.php` を置き、`WHITEROOM_WP_PARSER=<dir> go test -count=1 -v -run '^TestWordPress' ./internal/wpblock` で動かす。
- `WHITEROOM_WP_FORMATTING`：`formatting.php`・`shortcodes.php`・`class-wp-embed.php` を置き、`WHITEROOM_WP_FORMATTING=<dir> go test -count=1 -v -run '^TestWordPress' ./internal/wpformat` で動かす。
- ファイルは、`gh api -H 'Accept: application/vnd.github.raw' 'repos/WordPress/wordpress-develop/contents/src/wp-includes/<ファイル名>?ref=7.1.4' > <dir>/<ファイル名>` か、`curl -fsSL -o <dir>/<ファイル名> https://raw.githubusercontent.com/WordPress/wordpress-develop/7.1.4/src/wp-includes/<ファイル名>` で取る。

ファズテストの探索（`-fuzz`）も、CI では動かさない。手で動かし（例：`go test ./internal/wpimport -run '^$' -fuzz '^FuzzBody$' -fuzztime 60s`）、見つかった入力のコーパス（`testdata/fuzz`）は、リポジトリに入れない（`.gitignore` にあり、`git add -f` で入れても、CI の `check` が落ちる）。

ビルド（構想書の 4.3）と保存の操作（構想書の 6.12 の 150）のベンチマークも、CI では動かさない。

- `WHITEROOM_BUILD_BENCH=<結果のディレクトリ> go test -count=1 -run '^TestBenchmarks$' -timeout 0 ./internal/build`：開発のマシンで約75秒（Linux だけ）。段階ごとのヒーププロファイルも書く。`GOGC`・`GOMEMLIMIT`・`GODEBUG` は、ビルドのプロセスに渡り、`results.md` に残る。
- `WHITEROOM_EDIT_BENCH=<結果のディレクトリ> go test -count=1 -v -run '^TestBenchmarks$' -timeout 0 ./internal/edit`：開発のマシンで約216秒。`WHITEROOM_EDIT_BENCH_POSTS=0,1000` で、試す件数を決められる（約10秒）。ストアは、テストのプロセスの中のデーモンに、ソケットファイルで繋ぐので、`TMPDIR` は、短いパスにする（ソケットのパスは107バイトまで）。
- どちらも、`-race` は付けず（付けると、失敗する）、`TMPDIR` を実際のディスクに置く（tmpfs・ramfs の上では、測る前に失敗する。上の `WHITEROOM_BENCH_TMPFS`）。結果のディレクトリに、`results.md`・`raw.jsonl` を書く。

サンプルサイト（`internal/build/testdata/site/`）をブラウザーで見るには、`go run ./cmd/whiteroom build -theme internal/theme/testdata/example -out <dir>/out -cache <dir>/cache internal/build/testdata/site` でビルドしてから、`go run ./cmd/whiteroom serve public <dir>/out` として、`http://127.0.0.1:8080/` を開く（Ctrl-C で止める）。`<dir>` はリポジトリの外にする（`-out`・`-cache` を省くと、サンプルサイトの中の `out/`・`cache/` に書く）。

WordPress のサンプル（`internal/wpimport/testdata/entries.xml`。スキーマファイルは `entries-schema.yaml`）を取り込んで、見るには、リポジトリの直下で、次のとおり動かす（構想書の 9.4）。`<dir>` は、リポジトリの外のディレクトリで、`<dir>/work` と `<dir>/site` は、まだ無いか、空にする。`<dir>/uploads` は、空のディレクトリを、あらかじめ作っておく（旧サイトの `wp-content/uploads` の写しの代わり。無いと、`import` が、開けないエラーで止まる。写しが空なので、サンプルのメディアは取り込まれず、レポートに残る。自分のサイトの写しなら、そのディレクトリを渡す）。

- `go run ./cmd/whiteroom wordpress propose -schema internal/wpimport/testdata/entries-schema.yaml internal/wpimport/testdata/entries.xml <dir>/work`：設定の案 `<dir>/work/settings.json` と、レポート `propose.txt` を書く。
- `<dir>/work/settings.json` の `site.timeZone`（空）を `Asia/Tokyo` などにする。直さないと、次のコマンドは `<dir>/work/settings.json:<行>:<列>: /site/timeZone: missing timeZone` で止まる。ほかの値（`site.postsPage`・`mailTags`・`menus` の `locations`・`fields.works`・`pageTemplates`）は、`propose.txt` の要確認の記録が示す。直さなくても、取り込める。
- `go run ./cmd/whiteroom wordpress import -theme internal/theme/testdata/example -uploads <dir>/uploads internal/wpimport/testdata/entries.xml <dir>/work <dir>/site`：サイトのディレクトリ `<dir>/site` と、レポート `<dir>/work/import.txt` を書く。
- `go run ./cmd/whiteroom build -theme internal/theme/testdata/example -out <dir>/out -cache <dir>/cache <dir>/site` でビルドし、`go run ./cmd/whiteroom serve public <dir>/out` で配信して、`http://127.0.0.1:8080/` を開く（Ctrl-C で止める）。`whiteroom init -theme internal/theme/testdata/example ... <dir>/site` で、保存先に取り込むこともできる。

保存先から動かして、管理 API を呼ぶには、次の順に動かす（コマンドは構想書の 9.4、API は 9.7。フラグは、それぞれの `help`）。開発では、DB デーモン `whiteroom-db`（Linux だけで動く）と管理サーバー `whiteroom serve admin` を、`go run` で、リポジトリの外の `<dir>` で動かし、次の点が違う。

- `<sock>` は、デーモンが `writer.sock` と `reader.sock`（と、書き手のロックの `writer.lock`）を作るディレクトリで、あらかじめ作っておく（`mkdir -m 0700 <sock>`）。ソケットのパスは107バイトまでなので、長い `<dir>` の下ではなく、リポジトリの外の短いパスにする（例：`$XDG_RUNTIME_DIR/whiteroom`）。
- `<dir>/config.yaml` には、`data: data`・`db: <sock>`・`site: <リポジトリ>/internal/build/testdata/site`・`theme: <リポジトリ>/internal/theme/testdata/example`・`out: out`・`cache: cache`・`tmp: tmp` を書く（パスは、このファイルのディレクトリからの相対か、絶対。`<リポジトリ>` は、このリポジトリの絶対パス）。以下の `-config <dir>/config.yaml` の代わりに、括弧の中のフラグでも渡せる（パスは、リポジトリの直下から）。
- `go run ./cmd/whiteroom-db init -config <dir>/config.yaml`（`-data <dir>/data`）：データディレクトリ `<dir>/data` を作る。
- `go run ./cmd/whiteroom-db serve -config <dir>/config.yaml`（`-data <dir>/data -db <sock>`）：デーモンを動かす。別の端末で動かし、Ctrl-C で止める（管理サーバーを止めてから）。起動メッセージ（標準出力）の終わりに、動くエンジンが出る（`go run ./cmd/whiteroom-db` は `engine: go`）。コアで動かすには、`internal/logdb/AGENTS.md` を見る。
- `go run ./cmd/whiteroom init -config <dir>/config.yaml -login admin -name Admin -email admin@example.com internal/build/testdata/site`（`-db <sock> -login admin -name Admin -email admin@example.com -theme internal/theme/testdata/example internal/build/testdata/site`）：最初の管理者を作り、サンプルサイトを取り込む。
- `go run ./cmd/whiteroom serve admin -config <dir>/config.yaml`（`-db <sock> -out <dir>/out -cache <dir>/cache -tmp <dir>/tmp -theme internal/theme/testdata/example internal/build/testdata/site`）：待ち受けは、既定の `127.0.0.1:8081` で、起動のビルドが `<dir>/out` に公開する。
- 別の端末で、`go run ./cmd/whiteroom serve public <dir>/out` として、`http://127.0.0.1:8080/` を開く。

`-out`・`-cache`・`-tmp` を省くと、サンプルサイトの中の `out/`・`cache/`・`tmp/` に書く（上の段落と同じ）。

## パッケージの置き場所

- パッケージは `internal/` の下に置く。`whiteroom` は、エンジン（`internal/logdb`）なしでビルドできる（`go list -deps ./cmd/whiteroom` に、`internal/logdb` も `internal/dbserver` も `internal/dbmaint` も出ない）。`whiteroom-db` は、タイムゾーンのデータ（`time/tzdata`）を持たない（`release/THIRD_PARTY_NOTICES.in` の前提）。この2つは、`internal/lintrules` のテストが、`go list -deps` で確かめる。役割は、それぞれのパッケージの doc コメントにある。コマンドは、`cmd/whiteroom`（`whiteroom`）と、DB デーモンの `cmd/whiteroom-db`（`whiteroom-db`）の2つで、サブコマンドは、構想書の 9.4。
- テーマ（5.4）の設定ファイルと翻訳ファイルの型・読み込み・検証は、コンテンツの検証が使うので、`internal/content` に置く（テーマのディレクトリを読み、テンプレートを実行するのは `internal/theme`）。
- ビルド・保存の操作・保存先・内蔵サーバー・インポートの間で、同じでなければならない規則（サイトのディレクトリのファイル名と文書の種類の一覧、問題の並べ方とテーマの問題の `theme/`、文書の大きさと `id` の確かめ、リダイレクトの `from` の比べ方、本体が決める出力パス）は、どれもが import できる `internal/content` に置き、パッケージごとに写さない（構想書の 4.3・6.6.6・6.6.8）。
- 出力先の形のうち、ビルドが書き、内蔵サーバーが読むもの（`releases`・`current`・`public`・`server.json` の名前、リリースの名前と `current` の指す先の確かめ、`server.json` の型）は、標準ライブラリだけの `internal/outdir` に置く（`internal/serve` は `internal/build` を import できない：`build` のテストが `serve` を使い、循環する）。リリースの名前を確かめる `internal/publish`・`internal/admin`・`internal/audit` も、これを使い、規則を写さない。読んだ `server.json` が、ビルドの書く形かの確かめは、`internal/serve` に置く（構想書の 4.3・9.5）。
- エンジンを開くのは、DB デーモン（`cmd/whiteroom-db` と `internal/dbserver`）と、その保守（`internal/dbmaint`）だけで、ほかのパッケージの本番のコードは、`internal/logdb` も `internal/dbserver` も `internal/dbmaint` も import しない（depguard の規則 `to-engine`）。
- 保存先に繋ぐテストは、プロセスの中のデーモンを通す（`internal/store`・`internal/dbclient` のテストは `dbtest` を、`cmd/whiteroom` のテストは `dbtest` と `storetest` を、ほかのパッケージのテストは `storetest` を使う。`internal/dbserver` と `internal/dbmaint` のテストは、デーモンのサーバーを、テストの中で直接開き、`internal/dbmaint` のテストの土台は、`internal/dbserver` のテストの土台の写し）。`storetest` は、保存先の時計（`storetest.Options` の `Now`。保存先の `store.CreateWithClock`・`store.OpenWithClock` に渡り、forbidigo の規則が、テストと `storetest` のほかでの使用を断る）と、デーモンの設定（`Daemon`。`dbtest.Options`）を渡せ、`account`・`edit`・`admin`・`publish` のテストの土台は、使う側の時計と同じ時計を、保存先にも渡す（テストの途中で、使う側の時計だけを替えるテストもあり、保存先が書けない時刻を試すテストは、そうする。保存先は、自分の時計が、記録に書けない時刻（構想書の 7.4）を返す間は、すべての `Update` を断る）。デーモンの保守（`internal/dbmaint` の修復・コンパクション・断絶の承認）を、保存先を通して確かめる統合テストは、`internal/store` にある（`internal/dbserver` と `internal/dbmaint` のテストは、`store` を import しない）ので、保守か、それが使う `internal/dbserver` のコードを直したら、`internal/store` のテストも動かす。`cmd/whiteroom` の `TestProcesses` だけは、2つの実行ファイルを、実プロセスで動かす（実行ファイルは、テストの実行ファイルと同じタグでビルドする：タグ `whiteroom_core` のテストは、コアを入れたデーモンを動かし、起動メッセージの `engine: core` を確かめる。タグなしは `engine: go`）。本番のコードは、データディレクトリを開かない（開くのはデーモンだけ）。
- ベンチマーク（`internal/store`・`internal/dbclient`・`internal/edit`・`internal/build` の `TestBenchmarks`）の表の作りと、測る中身は、それぞれのパッケージに置く（`internal/benchtest` は、結果に、マシンとランタイムを残す土台）。
- デーモンの保守（`whiteroom-db compact`・`whiteroom-db accept-break`・`whiteroom-db repair`。`internal/dbmaint`）は、記録を、`audit.Decode` が読むのと同じ形で読み（`dbschema.ParseRecordID`。形は `dbschema` に写してあり、`internal/store` のテストが `audit.Record` との一致を確かめる。`dbschema.RecordShape` は、そのテストだけが使う）、使うのは `log`・`n`・`prev` と、バイト列のハッシュだけで、`internal/audit` は import しない（3.6）。`audit.Record` に、メンバーを足すときは、`dbschema` の型も足す。ハッシュチェーンの開始点と、承認済みの断絶と、穴と、承認済みの連番欠落の表 `chains` は、保守（`compact`・`accept-break`・`repair`）だけが書く。保存先に書く本番のコードは、書き込みごとに記録を足す（足さない書き込みは、保存先が断る。7.4）。
- パスワードとトークンの平文は、保存先にも、エラーメッセージにも、応答と記録にも出さず、URL のパスとクエリにも入れない。例外は、セッションのトークンを渡す `Set-Cookie`（ログインと本人のパスワードの変更の200）と、招待（201）と再設定（200）のレスポンスボディの `token` だけ（7.3・9.6・9.7）。`cmd/whiteroom` のコマンドも、パスワードは標準入力だけから受け取り（端末では、エコーなしで読む）、引数・フラグ・環境変数・設定ファイルでは受け取らず、再設定のトークンを出力しない（9.4）。
- `internal/wpimport` のメディアの変換（`Media`）は、原本を、サイトのディレクトリの `files/` に書く（ほかの変換は、Go の値を返すだけ。6.10.5）。段階を順に呼ぶ `Run`（6.10.5）も、`Media` を呼ぶので、原本を `files/` に書く。`WriteSite`（`write_site.go`）は、`Run` を1回呼び、変換した文書を、サイトのディレクトリの全体（下書きのリビジョンと、その要確認の記録を含む）として書く。`whiteroom wordpress`（`cmd/whiteroom`）が、`wpimport` を使う唯一のパッケージで、段階を別に呼ばず、`WriteSite` を通して `Run` だけを呼ぶ（`wpimport` を使えるパッケージは depguard の規則 `to-wpimport` が、`internal/wpimport` の外から `Run` と段階のメソッドを呼ばないことは forbidigo の規則が確かめる）。`Run` が順に呼ぶ段階と、推測（`ProposeSettings`）の入り口は、公開するメソッドの名前のファイルに置く（`Terms` は `terms.go`、`TermCopies` は `term_copies.go`、`Site` は `site.go`、`ProposeSettings` は `propose.go`、`PlanEntries` と `PlanMedia` は `plan.go`。1つのエントリーの部分は `entry_*.go`）。`settings.go` は、設定の型とその読み書きだけを持ち、段階をまたいで使う補助は、役割ごとに `meta.go`・`pointer.go`・`report.go`・`text.go` に置く。メニュー・フォーム・リダイレクトの記録は、`report.go` の `addNoAt` で足す（`@` を `%40` に書き換える。この3つのファイルの `Report.Add` は、forbidigo の規則が断る）。
- 実行ファイルに入る第三者の作品（データも）を足したら、`release/release.nix` の `sections` と `requiredNotices` に、その節を足す（2つの数が違うと、`release.nix` の `assert` が落ちる）。第三者のデータを持つパッケージは、そのライセンスのファイル（名前に `LICENSE` を含む）を、パッケージのディレクトリに置く。`internal/lintrules` のテストは、2つのコマンドの依存（`go list -deps`）のパッケージにあるライセンスのファイルが、どれも `release.nix` の節の本文であることと、その節の、`THIRD_PARTY_NOTICES.in` の `In:` の行が、そのパッケージを持つコマンドと合うことを確かめる。
- パッケージ間の依存方向（どのパッケージを import してよいか）は、`.golangci.yml` の depguard の規則が正で、`golangci-lint run` と、`internal/lintrules` のテスト（「規約」）が確かめる。向きは規則を直して変え、理由は、規則の `desc` に書く（違反の報告に出る）。
- 作るファイルか、原本を調べた結果が変わる変更をしたら、`internal/imaging/imaging.go` の `processingVersion` を上げる（キャッシュのキーとページの `?v=` に入るので、上げないと、キャッシュの古いファイルが使われる）。
- エンジンのファイル形式を変えるときは、`internal/logdb/format.go` の `formatVersion` を上げる。プログラムは、`formatVersion` の1つ前の版も読む（バージョンはヘッダーのみに記録し、形を変えたファイルのデコードは、ヘッダーのバージョンで分ける）。テストは、`setFormatVersion`・`withFormatVersion`（`internal/logdb` のテスト）と `logdb.SetFormatVersion`（ほかのパッケージのテスト）で版を上げ（版は、テストだけが変える値の変数 `testKnobs`〔`internal/logdb/knobs.go`〕の欄 `format` に入る）、forbidigo の規則が、テストのほかの使用を断る（構想書の 3.5）。
- 独自ストレージ層の表を変えるとき（インデックスの行が依る `content.SchemaVersion` と要約の項目、アカウントとセッションの行の JSON、監査の記録の JSON（`internal/audit`。7.4）、頭の表、印と、削除・承認済みの断絶・穴・承認済みの連番欠落のイベント（0x02〜0x05）、ハッシュチェーンの開始点と、承認済みの断絶と、穴と、承認済みの連番欠落の表 `chains` の行と、損失の承認記録の表 `lost` の行を変えるとき）は、`internal/dbschema/tables.go` の `dbschema.TableVersion` を上げる（表の更新は `internal/store/schema.go` に書く）。
- デーモンと保存先が話すプロトコルのバイトレイアウトを変えるときは、`internal/dbwire/frame.go` の `dbwire.Version` を上げる（`main` ブランチに入った版のバイトレイアウトは書き換えず、変えるときは新しい版にする）。
- `main` ブランチに入った版の形と表は書き換えない（その版で書いたファイルを、後の版でも読むため。更新の仕方は、構想書の 3.4・3.5・3.6・7.3）。
- インポートの ID の作り方を変えるときは `internal/wpimport/id.go` の `idVersion`（文字列の最後の数）を上げる（インポート直した ID が、本文のブロックの ID も、変わるので、構想書の 6.10.5 の ID の規則も合わせる）。

## 生成するファイル

次のファイルは、`go generate` か、テストの `-update`（`go test ./internal/<パッケージ> -run <テスト> -update` のように、パッケージの後ろに書く）で作り、手で編集しない。作るものが変わる変更をしたら作り直し、差分を確かめる。

- `go generate ./internal/nfc`・`go generate ./internal/yaml`・`go generate ./internal/html`：表とテストデータを、Unicode の UCD・yaml-test-suite・HTML Standard と html5lib-tests と web-platform-tests から取得して作る（ネットが要る）。HTML Standard の構文解析の変更に追従するときは、構想書の 6.12 の 101。
- `go generate ./internal/webp`：開発シェルの libwebp と libvpx のツールで、`testdata/vectors/*.webp` と `vectors.json` を作る。`flake.lock` の更新で、これらのツールの版が変わったら作り直す（新しい版のツールは、違うファイルと期待値を書くことがある）。
- `go generate ./internal/build`：サンプルサイト（`internal/build/testdata/site/`。構想書の 6.11）の `files/`（メディアの原本）と `media/`（メディアの文書）を作る。原本は Go の標準ライブラリの書き出しで決まるので、Go の版を上げて変わったら、`internal/build/testdata/out/` も作り直す。ほかの文書は手で書く。6.11 の例のものは、`internal/content/testdata/` の同じ例のファイルの写しで（メディアの文書は、`gen/main.go` が書く写しで、ハッシュ・大きさ・幅と高さは、原本のもの）、例を変えたら、両方を変える。2つのテストデータの写しは、`internal/build` の `TestSampleCopies` が比べ（対応の表は `copies_test.go`。`internal/content/testdata/` の例と同じ ID の文書が、表に無ければ、`TestSampleCopiesListed` が落ちる）。
- `internal/theme/testdata/example-out/`：`TestExamplePages` の正解。
- `internal/render/testdata/out/`：`TestGolden` の正解（`internal/render/classes.css` を変えると、`site.css` が変わる）。サンプルテーマ（`internal/theme/testdata/example/`）を変えたときは、`internal/theme/testdata/example-out/` と `internal/build/testdata/out/` と `cmd/whiteroom/testdata/wordpress/` と `internal/wpimport/testdata/out-blocks/`・`out-classic/`（`render.txt`）の作り直しも要ることがある（`assets/css/style.css` を変えると、`?v=` が変わる）。
- `internal/build/testdata/out/`：`TestSampleSite` の正解で、`cmd/whiteroom`・`internal/serve`・`internal/edit`・`internal/publish` のテストも使う。Go のマイナー版を上げると、ビルドが作る画像の `?v=` が変わり、`manifest.txt` とほとんどのページが変わることがある。そのときも作り直し、それだけが変わったことを確かめる（サイトの CSS・ページの CSS・PDF・テーマの assets は変わらない）。
- `internal/wxr/testdata/*.json`：`TestRead` の正解。
- `internal/wpimport/testdata/` の `out/`・`out-blocks/`・`out-classic/`・`out-entries/`・`out-polylang/`：`TestImportSample`・`TestBodies`・`TestClassicBodies`・`TestEntriesSample`・`TestPolylangSample` の正解。`-run` を付けないと、5つとも書き直す。
- `cmd/whiteroom/testdata/wordpress/`：`TestWordPressSampleSite` の正解（`go test ./cmd/whiteroom -run TestWordPressSampleSite -update`。このディレクトリを消してから書く）。`internal/wpimport` の変換か、`entries.xml`・`entries-schema.yaml` を変えたとき（`out-entries/` も変わる）、サンプルテーマを変えたとき、Go のマイナー版を上げて、ビルドが作る画像の `?v=` が変わったときに、作り直し、変わったものだけを確かめる。
- テストの WXR などは手で書き、WordPress の書き出し・応答と、WordPress（と Contact Form 7）のコードの文は写さない（第三者のデータを使わない。仕様から作った第三者のデータの扱いは、構想書の 1.2）。

## 規約

- コードと設定ファイルのコメントは英語で、最小限にする。消すと誤った「修正」を招く箇所にだけ、短い1行で書く。
- doc コメントは、名前だけで分からないときだけ書く。公開する識別子のすべてには付けない。
- ドキュメントは日本語で書く。ただしリポジトリの直下の `README.md` は英語で、バッジを除いて150字以内を目安にする。
- 実装（テストと生成器を含む）は、`docs/` を読まない（構想書に、実装からの依存を作らない）。構想書は、設計の概要だけを持ち、例・表・細かい規則は持たない（細部は、実装とテストが正）。テストは、実装の中の写しどうしだけを比べる（「生成するファイル」）。
- コミットは Conventional Commits で、type にスコープを付ける（`type(scope): 説明`。スコープは、変えた所の名前：パッケージのパスの末尾〔`store`・`logdb/core`〕や、`nix`・`ci` など）。type は `feat`・`fix`・`docs`・`refactor`・`test`・`build`・`ci`・`chore` など（`update`・`add` は使わない）。説明と本文は日本語（例：`build(nix): 開発環境の Nix flake を追加`）。
- 機械で確かめられる規約は、`.golangci.yml` の golangci-lint の規則にする（import の向きと外部のモジュールは depguard、テストだけが使う識別子と、呼べるファイルが決まっている関数と欄と、使わないと決めた標準ライブラリの関数と、出力が入力だけで決まるパッケージの、時刻・乱数・ネットワーク・ほかのプログラムは forbidigo、`internal/edit` の外の本番のコードが作る `edit.Op` の `Check` は exhaustruct_v5、`go.mod` の行は gomoddirectives）。このモジュールのパッケージを import するパッケージを足すときは、depguard に、そのパッケージの規則を足し、規則 `stdlib-only` から、そのディレクトリを除く（書き方は `.golangci.yml` のコメント）。本番の規則とテストの規則を分けるときは、テストの規則には、テストのファイルが実際に import するものだけを書く（本番の規則の許可を写さない）。呼べるファイルが決まっている関数と欄（`store.Open`・`edit.New`・`account.System`・テストのフック・エンジンの `os` など）は、決まったファイルのほかでの使用を、forbidigo の規則が断る（ファイルは、`exclusions.rules` の `path` と `path-except` で決まる）。使わないと決めた標準ライブラリの関数は、環境変数を読む `os` の関数と、`Content-Type` をシステムの表か中身から決める関数と、`os.DirFS` で、本番のコードのすべてで断つ（ベンチマークの土台 `internal/benchtest` は、環境変数を結果に残すので、除く）。コマンドから受け取ったパスを繋ぐ `filepath.Join`・`Clean`・`Dir` を断つ規則は、`cmd/`・`internal/configfile`・`internal/wpimport` の本番のコードに当たる（`fspath` で繋ぐ）。いまの時刻と乱数を断る forbidigo の規則は、ビルド・レンダリング・テーマ・インポートの本番のコードに当たり（乱数は、一時のファイルの名前だけに使い、その行に `//nolint:forbidigo` を付ける）、ネットワークとほかのプログラムを断る規則は、ビルド・レンダリング・テーマの本番のコードだけに当たる（インポートは、メディアと REST API を読み込む）。当たるパッケージは、`.golangci.yml` の `exclusions.rules` の `path-except` の一覧で決まるので、ビルドかインポートが使うパッケージを足すときは、一覧に足すかを決める。forbidigo の規則をファイルで絞るときは、`exclusions.rules` に、`path`（そのファイルにだけ許す）か `path-except`（そのファイルにだけ当てる）と、規則の `msg` の初めを `text` に書き、`msg` を直すときは `text` も直す。規則を足すか、範囲を直したら、範囲の中と外のファイルに違反を一時的に書き、中のものだけが報告されることを確かめる（正規表現を誤ると、規則が黙って効かなくなる。golangci-lint は、同じ行の違反を1つしか報告しないので、1行に1つ書く）。
- 規則を足すか直したら、`golangci-lint config verify` と `golangci-lint run` と `go test ./internal/lintrules` を通す。テストは、`.golangci.yml` の depguard の規則を読み、モジュールのすべての `.go` ファイル（ほかの OS だけのもの・タグ付きのもの・`//go:build ignore` のものも）の import と照らして、`files` の glob（`!` の除外も）が、どれかのファイルに当たること、どのファイルも、`stdlib-only` か、ほかの strict の規則に当たること、strict の規則の許可が、当たるファイルのどれかに使われること、どの import も、当たる規則のすべてが許すこと、`deny` の `pkg` が、モジュールにあるパッケージ（`/` で終わるものは、その下にパッケージのあるディレクトリ）を指すことを確かめる。depguard は直の import しか見ないので、コマンドの依存の閉包（上の「パッケージの置き場所」の2つ）は、同じパッケージの別のテストが、`go list -deps` で確かめる。`deny` だけの規則（`to-*`）は、除外が広すぎて、断るべきファイルまで外れていることと、実在する別のパッケージを `deny` に書いたことが、テストでは分からないので、足すか直したら、除外の外の、断るべきファイルに、`deny` のパッケージの import を一時的に足して、その規則が報告することを確かめる（strict の規則の `deny` は、許可に無い import を、どのみち断るので、わざと破らない）。テストは、depguard の照合の意味（glob・許可と `deny` の探し方・`$gostd`・`import "C"` の扱い）を写しているので、`flake.lock` の更新で、golangci-lint が使う depguard の版が変わったら、写した版（`internal/lintrules/depguard_test.go` の初めのコメント）と照らして、写しが合うかを確かめ直す。
- `.github/workflows/release.yml` は、リリースを公開するので、action を、タグでなく、コミットの SHA で固定し、権限は、ワークフローの既定を `contents: read` にして、公開のジョブ `publish` だけに `contents: write`・`id-token: write`・`attestations: write` を与え、どのジョブにも `timeout-minutes` を置く（`ci.yml` の action は、タグのまま）。`internal/lintrules` のテストが、このファイルを、行ごとに読んで確かめる（`internal/yaml` は、ブロックスカラーを読めない。字下げは、2つの空白ずつ）。
- golangci-lint は、linux で、ビルドタグを付けないときにビルドするファイル（と、`run.build-tags` のタグ `whiteroom_core` で入る、コアのバインディングのファイル）だけを見るので、ほかの OS だけのファイル（`lock_other.go`・`cmd/whiteroom/terminal_other.go`・`internal/dbserver/peer_other.go`・`space_other.go` など。デーモンの `peer_linux.go`・`space_linux.go` は linux で見る）と、タグを付けたときだけ入るファイル（`race_test.go` など）は、golangci-lint のどの規則も確かめない（depguard の規則との照らし合わせだけは、`internal/lintrules` のテストが、これらのファイルにもする）。
