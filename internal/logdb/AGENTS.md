# AGENTS.md（internal/logdb）

エンジン（`internal/logdb`）とコア（`internal/logdb/core`）を触るときの決まり。リポジトリの直下の `AGENTS.md` の決まりも、すべて当てはまる。

## 開発シェル

- `nix develop .#core` では、既定のシェルの道具に、GNAT 15・gprbuild・GNATprove・z3・cvc5 が加わる（GNAT は、PATH の最後に置くので、cgo の C コンパイラーは、既定のシェルと同じ gcc のまま。既定のシェルは、変わらない）。

## コマンド

Ada/SPARK のコア（`internal/logdb/core`。構想書の 3.6）のコマンドは、`nix develop .#core` の中で、リポジトリの直下で実行する。CI の `core` ジョブは、ビルドと、`go vet -tags whiteroom_core ./...` と、バインディングのテスト（`-race ./internal/logdb/core`）を動かし、コアを通る、エンジンのテストは、`core-tests` ジョブ（下記）が、証明は、別のワークフロー `.github/workflows/prove.yml` の `prove` ジョブが動かす。`core` と `core-tests` は、aarch64（`ubuntu-24.04-arm`）でも、同じ手順で動く（`core-arm64`・`core-tests-arm64`）。証明は、x86_64 だけ。

- `sh internal/logdb/core/build.sh`：gprbuild で `ada/lib/libwrcore.a` を作り、`ld -r --whole-archive` で、1つのオブジェクト `internal/logdb/core/wrcore_linux_<GOARCH>.syso` にする（何も変えていなければ約3秒。きれいな状態からは約10秒。どのディレクトリからでもよい。スイッチを変えると、作り直す〔`gprbuild -s`〕。`GOARCH` が、ホストのもの〔`GOHOSTARCH`〕と違えば、断る。クロスビルドはしないので、ほかのアーキテクチャーの `.syso` は、そのアーキテクチャーのマシンで作る。構想書の 9.4 の「リリースと配布」・6.12 の 302）。Ada を直したら、テストの前に毎回動かす（古い .syso は、`TestFresh` が断り、`build.sh` を名指す）。C のファイル `ada/c/crc_hw.c`（SSE4.2 の CRC。証明の外）も、gprbuild が `.a` に入れる。
- `systemd-run --user --scope -p MemoryMax=12G gnatprove -j0 -P internal/logdb/core/ada/core.gpr`：証明。前の結果を `ada/obj/` に残し、変わったユニットと、それを使うユニットだけを証明し直す（1つのユニットを直している間は、`-u <ファイル>` で、そのユニットだけ）。すべてを、はじめから証明するのは、CI の `prove` ジョブ（前の結果を持たないので、`-f` なしで、はじめから証明する）だけで、手元では、`-f` で動かさない（`prove` ジョブは、証明の入力（`internal/logdb/core/ada/` の下・`flake.nix`・`flake.lock`・ワークフローのファイル）が変わったときだけ動き、手でも動かせる。ubuntu-latest で、`-j0` で、ジョブ全体で約20〜34分（2026-12-10 の実行は32分）で、60分で打ち切り、動かし直す。開発のマシンでは、`-j1` が36分を超えても終わらなかった）。手元の増分は、何も変えずに、証明の直後は約10秒、1つのユニットの本体を変えると約34〜43秒で、仕様を変えると、それを使うユニットも証明し直す（`Core.Crc` の仕様を変えると、それを使うほとんどのユニットを証明し直し、約845秒かかった。1つのユニットだけを `-u` で証明すると、`Core.Write_Order` は約33秒、新しいユニット `Core.Compact_Order` は約1分48秒）。設定は、project ファイルの `Proof_Switches`（`--level=2 --prover=cvc5,z3`。時間でなく、step の上限を使うので、マシンの負荷と `-j` で結果が変わらない。未証明の検査と警告は、エラー）。手元でも、設定は弱めない（CI と結果が分かれる）。未証明の検査を残さず、`pragma Annotate` や `pragma Assume` で正当化もしない（`gnat.adc` の `pragma SPARK_Mode (On)` で、SPARK の外と書いたユニットのほかは、すべて証明の対象になり、`TestSource` が、`pragma Annotate`・`pragma Assume` が無いことと、SPARK の外のファイルの一覧を確かめる）。証明が重くなったときの注意は、構想書の 3.6 の「証明」の「証明を書くときに分かったこと」。
- `go test -race -tags whiteroom_core ./internal/logdb/core`（約30秒。2026-12-06）・`go test -race -tags whiteroom_core -run Core ./internal/logdb`（コアと Go 版エンジンを比べるテスト。名前に `Core` を含める。コア版エンジンのテストマトリクスと、Go 版エンジンとの比較と、相互読み込みの互換性テストも入る。約120秒。2026-12-06）・`go vet -tags whiteroom_core ./...`：コアを使うテストは、タグ `whiteroom_core` が要る。タグなしの `go build ./...`・`go test ./...` は、コアに触れず（`go test ./internal/logdb/core` は `[no test files]`。エンジンは、Go 版エンジン）、`golangci-lint run` は、タグ有りのファイルも見る（`run.build-tags`）。
- エンジンを使うパッケージを、コアで動かす（CI の `core-tests` ジョブ。`build.sh` の後。`systemd-run --user --scope -p MemoryMax=12G` の中で、`TMPDIR` を短いパス〔ソケットのパスは107バイトまで〕にする）：`go test -race -count=1 -timeout 20m -tags whiteroom_core <パッケージ>`（パッケージの一覧は、`.github/workflows/ci.yml` の `core-tests` ジョブの `CORE_PACKAGES`。コアをリンクするテストの実行ファイルが、一覧から漏れると、同じジョブの `packages` の段が落ちる）。実経過時間は約7分（`TMPDIR` は tmpfs。2026-12-06）。タグ付きのビルドの既定のエンジンはコアなので、保存先を使うテストは、すべてコアを通る。CI の同じジョブは、コアを組み込んでビルドしたデーモンの `help` に、`engine: core` の行があることも確かめる。CI での時間は、x86_64 が12〜17分、aarch64（`core-tests-arm64`）が10〜11分（2026-12-06。ランナーの揺れがある。構想書の 3.6 の「計測結果」）。
- デーモンを、コアを組み込んでビルドして動かす（`nix develop .#core` の中。リポジトリの直下）：`sh internal/logdb/core/build.sh` の後、`go build -tags whiteroom_core -o <bin>/whiteroom-db ./cmd/whiteroom-db`。`<bin>/whiteroom-db help` の初めの行は `engine: core`（タグなしのビルドは `engine: go`）で、`serve` の起動メッセージは `(writer: user N; engine: core)` で終わる。デーモンの公式ビルドは、これ。
- 構想書の 9.4 の例のデーモン（`whiteroom-db serve`）を、`go run` で、コアを組み込んで動かすには、`nix develop .#core` の中で、`sh internal/logdb/core/build.sh` の後に、`go run -tags whiteroom_core ./cmd/whiteroom-db serve …`（`engine: core`。ほかのコマンドは、どちらのビルドでも同じ）。
- `WHITEROOM_LONG_TESTS=1` のテストは、タグ付き（`nix develop .#core` の中。`-tags whiteroom_core`。コアが既定のエンジン）では、Go 版エンジンの長い版と同時に動かして、約25分（2026-12-06）。
- `WHITEROOM_STORE_BENCH` で、コア版エンジンを測るときは、`nix develop .#core` の中で、`build.sh` の後に、`-tags whiteroom_core` を付ける（`WHITEROOM_EDIT_BENCH`・`WHITEROOM_DAEMON_BENCH` も同じ）。
- `WHITEROOM_STORE_BENCH_LAYERS` で選ぶ、Go 版エンジンとコアの比べ（#112）は、`log-hybrid` だけで、1つのエンジンあたり約5分。
- `WHITEROOM_LONG_TESTS=1 go test -count=1 -timeout 120m -tags whiteroom_core -run Core ./internal/logdb`（`nix develop .#core` の中）：コアと Go 版エンジンを比べるテストの長い版（`TestCoreDecideMatrix`・`TestCoreDecideCrashImages`・`TestCoreSalvageMatrix`。傷の数と、クラッシュ時のディスクイメージの数が増える。コア版エンジンのテストマトリクス〔`TestCore*Matrix`〕と、相互読み込みの互換性テスト〔`TestCoreCrossOpen`〕も、傷とクラッシュの数が増える）。`-race` なし。開発のマシンで約6分（372秒。2026-12-07）。
- `go test -run '^$' -bench . -benchmem -benchtime=1s -count=3 -tags whiteroom_core ./internal/logdb/core`・`go test -run '^$' -bench ScanSegment -benchmem -benchtime=1s -count=3 -tags whiteroom_core ./internal/logdb`（`nix develop .#core` の中）：コアのベンチマーク（cgo の呼び出し・CRC-32C と `hash/crc32`・フレームと本体のデコード・`decide` のイベント・修復の走査と Go の読み・書き込み順序の指示の呼び出し〔`BenchmarkWrite*`〕）。開発のマシンで約1分。`-race` は付けない。計測結果は、構想書の 3.6 の「計測結果」。
- dm-log-writes（電源断の記録）：`nix build -L .#dmlog` で、記録と確かめを、仮想マシンの中で動かす（root は要らず、KVM が要る。開発のマシンで約14分〔843秒。2026-12-07〕。ワークロードは、プロセスの中のデーモンを通り、エンジンはコア：`vm.nix` が、cgo とタグ `whiteroom_core` で、`build.sh` の後にビルドする）。実機での記録（root が要る）と、記録の確かめ（`WHITEROOM_DMLOG`）の動かし方は、構想書の 3.5 の「テスト」。
- コアとの比較用ファズテスト（`FuzzCore*`。11本。`FuzzCoreWrite` は、書く側〔コンパクションを含む〕の比べ）は、`nix develop .#core` の中で、タグを付けて、1本ずつ動かす（`go test -tags whiteroom_core ./internal/logdb -run '^$' -fuzz '^FuzzCoreHead$' -fuzztime 5m -fuzzminimizetime 5s`。11本で約55分。`systemd-run --user --scope -p MemoryMax=12G` の中で）。

## 生成するファイル

- `go generate ./internal/logdb/core`：`gen/main.go` が、CRC-32C の表のユニット `ada/src/core-crc-table_data.ads`・`core-crc-table_data.adb`（表の定数と、表の関係の補題を述べる、証明する SPARK のユニット）を作る。中身が変わらないときは、書き直さない（`TestFresh` が、時刻を比べるため）。

## エンジン

- デーモンのために、エンジンに足したのは、読むだけの `Tx.ScanAfter`（途中のキーから続けて読む。3.5・3.6）と、デーモンの修復が使う `Salvage` と `Apply`（壊れた保存先を、何も変えずに読み、読めるものを、新しい世代に書く。3.5 の「メンテナンスモード」）。
- エンジンの読み手は無く（`OpenReader` は外した。6.12 の 281・303）、デーモンの `Backup` は、書くプロセスのメソッド `(*DB).Backup`（最後のコミットから写す。3.5 の「ほかのプロセス」・3.6 の「メンテナンスコマンド」）。
- コアのために、エンジンに足したのは、エンジンの実装インターフェース（`impl`。`impl.go`。Go の `goImpl`〔`go_impl.go`〕と、タグ `whiteroom_core` の `coreImpl`〔`impl_core.go`〕。既定は、ビルドで決まる：`impl_core.go`・`impl_go.go` の `defaultImpl`。`logdb.Engine()` が、動く実装の名前〔`core`・`go`〕を返す）と、それを DB ごとに決める、パッケージの中だけの口（`Options` の公開しない欄 `impl`。`(*Options).pickImpl()` だけが読む。`DB` の欄 `drv`、書き込みパスの `writeDriver`。`driver.go`。口を決めるのは、テストだけ）と、止まった後のチェックポイントのやめ方（`db.stopErr`。3.5 の「失敗の扱い」）。
- エンジンの実装インターフェース（`Options` の公開しない欄 `impl`）は、テストだけが決める（forbidigo の規則 `^logdb\.Options\.impl$`。複合リテラルの欄の名前に書くと、forbidigo は見ないので、`TestDriverNamedOnce` が、本番のソースで、`Options` の欄 `impl` を名指すのが、読む `(*Options).pickImpl()` だけであること、`DB` の欄 `drv` を名指すのが、設定する所と使う所の、決めた関数だけであること、`Options` と `DB` の複合リテラルが、欄の名前を省かないことを確かめる）。
- `TestOverlapOnlyThroughImpl` は、`go_*.go`（Go の、コアと重なる部分）が宣言する最上位の名前を、本番のソースが、`go_*.go` と短い例外の表のほかで、実装インターフェースを通さずに使わないことを確かめる。
- テストだけが変える値（フォーマットバージョンの移行のテストの版・レコードの本体の上限・ベースのレコードの大きさ・コアの判定が操作の記述子に取る場所の数の、初めと上限）は、`knobs.go` の変数 `testKnobs`（型 `testKnobSet`）に置き、本番は、同じファイルの関数（`currentVersion`・`maxBody`・`baseBytes`・`coreOpsStart`・`coreOpsMax`）だけで読む（forbidigo の規則 `^logdb\.(testKnobs|testKnobSet\..+)$`。forbidigo は、欄のセレクターを型の名前で照らすので、規則は型も名指す。ほかのパッケージのテストは `logdb.SetFormatVersion` で版を変え、これも forbidigo の規則が守る）。テストだけが変える値を足すときは、この変数に欄を、このファイルに関数を足す。
- データディレクトリの中の名前と形の規則は、`layout.go` に置く：名前の定数（一時ファイルの接頭辞を含む）、セグメントとオブジェクトの名前を作る・読む関数、レイアウトの表と、それから作る関数（`makeEntries`）と確かめる関数、一時ファイルの判定と一覧、ほかの世代のセグメントを、最後のものから消す繰り返し（`removeOtherSegments`）。書く側と、回収（`gc.go`）と、修復の計画（`salvage.go` の `removals`）は、どれも、ここの名前と判定を使うので、名前を足すか変えるときは、ここを直す（#204）。

## コア

- Ada/SPARK のコア（3.6）：バインディングは `internal/logdb/core`（cgo のファイルは `//go:build linux && cgo && whiteroom_core`。`build.sh` が作る `wrcore_linux_<GOARCH>.syso` を、パッケージの一部としてリンクする。`#cgo LDFLAGS` で `.a` を指すと、コアを作り直しても、テストの結果が `(cached)` のままになる）、Ada のコアは `internal/logdb/core/ada/`（`core.gpr`・`gnat.adc`・`src/`）。
- `internal/logdb` の、タグ付きのファイル（`core_write.go`・`core_compact.go`・`core_decide.go`・`core_salvage.go`・`core_codec.go`・`core_convert.go`・`impl_core.go`）が、本番のコードとして使い（depguard の規則 `to-core` は、`internal/logdb` のファイルだけに import を許す。テストも）、デーモンの公式ビルド（タグ `whiteroom_core`）は、コア版エンジン（#112）。
- タグなしのビルドは、コアに触れず、Go 版エンジン。
- `go list -deps ./cmd/whiteroom` に、コアは出ず、`cmd/whiteroom-db` の依存にも、タグなしでは出ない（タグ付きでは、エンジンを通して出る）。
- Go の、コアと重なる部分（エンコードとデコード・`decide`・チェックポイントの読み・修復の走査・Go の書き込みパス）は、消さずに残し、本番のコードは、エンジンの実装インターフェースだけから呼ぶ（Go の側は `go_*.go` に置く。`TestOverlapOnlyThroughImpl` が、`go_*.go` が宣言する最上位の名前を、`go_*.go` と短い例外の表のほかで使わないことを確かめる。表に無い使用と、使われない項目は、落ちる）。
- `internal/logdb/core` に、C とアセンブリのファイルは置かない（cgo が、バインディングにコンパイルしてしまう。C が要るなら `ada/` の下）。
- C は、`ada/c/crc_hw.c`（ハードウェアの CRC。証明の外。x86-64 は、SSE4.2 の `crc32` 命令で、PCLMULQDQ もあれば、512バイトずつの3本の流れを、PCLMULQDQ で結ぶ。aarch64 は、`crc32c` 命令の1本の流れ〔3本の流れは、CI の測りで、1本の1.3倍に届かず、採らなかった〕。状態も、起動のコードも持たず、CPU は、呼ぶたびに〔x86-64 は `cpuid`、aarch64 は `getauxval(AT_HWCAP)`〕確かめ、ビットを名前〔`bit_SSE4_2`・`bit_PCLMUL`・`HWCAP_CRC32`〕で問う。`Core.Crc.Update` が、4KiB〔`Hw_Min`〕以上で呼ぶ。テストが呼ぶ入り口 `wr_crc32c_hw_with` は、CPU の機能の語〔`cpuid` の ECX か、`AT_HWCAP`〕を引数に受け、道〔0 なし・1 1本の流れ・2 3本の流れ〕を返す）だけで、`TestCSources` が確かめる。

コアの規則：

- メモリを確保しない。
- 呼び出しが返った後に、Go のメモリへのポインターを持たない。
- 入り口（`core-c_api.adb`・`core-c_api-decide.adb`・`core-c_api-formats.adb`・`core-c_api-salvage.adb`・`core-c_api-write.adb`・`core-c_api-compact.adb`。SPARK の外）で、引数を、コードで確かめ直す（証明は、呼ぶ側が事前条件を守ることを前提にするので、契約には頼らない）。
- `adainit` を呼ばず（GNAT のシグナルハンドラーが、Go のものを置き換える）、libgnat をリンクしない（失敗した検査は、`core-checks` の `__gnat_rcheck_*` が、検査と場所を標準エラーに書いて、`abort` する）。
- すべてのユニットは、エラボレーションのコードを持たず、状態を持たない。
- `TestSymbols` が、.syso の未定義のシンボルを、libc の名前の表と照らす（表は、コンパイラーが呼びうる `memcpy`・`__stack_chk_fail` も許す。実際の未定義は、`abort`・`write`・`memcmp`・`memmove`・`memset`・GOT だけで、x86-64 の SSE4.2 の C を足した後も、変わらない。aarch64 は、`getauxval` も使い、表は、これも許す）。
- SPARK の外は、C API のエントリーポイント（`Core.C_API` と、その子の `Decide`・`Formats`・`Salvage`・`Write`・`Compact`）・`Core.Checks`・`Core.Crc.Hw` の本体（仕様は SPARK。C の `crc_hw.c` を呼ぶ）だけで、ほかのユニットは、すべて証明する（SPARK の外のファイルを足すときは、`source_test.go` の一覧にも足す）。

- 失敗理由コード（`Core.Failures.Reason`）は、末尾に足すだけで、並べ替えない（位置が符号。Go の `ReasonXxx` と、文（`(*Failure).Reason`）を、同じ順に足す。`TestCodes` が、名前を、`Core.Failures.Reason` と、同じ順に照らす）。
- 新しい構造体は、`core.h` と、Ada の `wr_abi` の符号と、Go の `abiSizes` と、`TestStructs` の表（`codes_test.go`）に足す（`TestABI` が、大きさと理由の数を比べ、`TestStructs` が、欄の型を順に比べる：型の違う欄の入れ替えは見えるが、同じ型の欄どうしの入れ替えは見えない）。

- 書き込み順序の指示（構想書の 3.2・3.3。3.5 の「書き込み順序の指示」）は、書き手（`Core.Write_Order`。型は `Core.Write_Model`）と、チェックポイント（`Core.Ckpt_Order`）と、コンパクション（`Core.Compact_Order`）の、別のコンテキストで、バインディングは `write.go` と、コンパクションの `compact.go`。
- 指示を `vfs` で実行する Go の部分（実行側。`coreDriver`）は、`internal/logdb` の、タグ付きの本番のコード `core_write.go`（コンパクションは `core_compact.go`）にある。
- 指示・役割・書く中身・フックの種類・結果は、末尾に足すだけ（バインディングの定数は、`core.h` の定義から取り（`C.WR_I_*` など）、`TestCodes` が、`core.h` の符号の族を、Ada の列挙（`WR_WANT_*` と `WR_PLACE_*` は、名前付きの数）と、位置と名前で照らし、`core.h` のすべての `WR_` の定義が、族に属し、バインディングが使うことも確かめる。新しい族は、`TestCodes` の表に足す。`wr_abi` の 26〜29 が数えるのは、指示の種類・役割・書く中身・フックの種類だけで、結果〔`WR_O_*`〕は数えない。コンパクションの構造体は、`wr_abi` の 31〜33〔`wr_compact`・`wr_compact_in`・`wr_offer`〕で数える。コンパクションが項目を求める符号〔`WR_WANT_*`〕と、Go が渡す項目の種類〔`WR_OFFER_*`〕も、末尾に足すだけ。新しい段階は、書き手は `Phase_Kind` の、チェックポイントは `Ckpt_Phase` の、コンパクションは `Compact_Phase` の、末尾に足す）。

コンテキストの規則：

- コンテキスト（書き手は 64 語、チェックポイントは 8 語、コンパクションは 24 語）は、Go が持ち、コアが、呼ぶたびに確かめ直す（検証用ワード。偽のコンテキストは断る）。
- Go は、コアが最後に返したコンテキストを、そのまま渡し（古いコンテキストは、コアに見分けられない）、コミットの途中の呼び出しには、始めの呼び出しと同じ入力とディレクトリの表を渡し、コミットの外は、NULL と 0 を渡す。
- 開くときの入力は、レコードの有無を、終わりがヘッダー（64バイト）の先にあることと同じにし、開くときの切る所は、あれば、終わりと同じにして渡す（合わなければ、コアが断り、バインディングは panic にする）。
- 書き手が、コンパクションが作ったセグメントを受け取る `Adopt_Compacted` には、Go が、コアが最後に返したコンパクションのコンテキストと、セグメントの値（世代・番号・最初の番号・終わり・版・レコードの有無）を渡し、コアが、コンテキストが、終わっていて、書き手を替えた後で、ヘッダーとファイル名が残ること・書き手が、まだ進んでいないこと・値の合いを確かめる（合わなければ、コアが断り、バインディングは panic にする）。
- コンパクションの始めの入力のほかの項目（オブジェクトのファイルとディレクトリ・ベースフレームの長さ・古い世代のセグメントの数）は、コアが求めたとき（`K_Want`）に、Go が渡す。
- Go 版エンジンが止まったかは、コミットと閉じるときの始めの呼び出しと、チェックポイントの毎回の呼び出しで渡す。
- 書き手のコンテキストと、チェックポイントのコンテキストと、コンパクションのコンテキストは、別（チェックポイントは、コミットと並んで動く。コンパクションは、コミットと同じ順番〔`sem`〕で動く）で、`Writer` は、並行に使えない。

## 規約

- Ada のコメントも英語で、最小限にする。スタイルの検査（`-gnatyy`・120桁）と、警告のエラー（`-gnatwa -gnatwe`）を通し、未証明の検査を残さない。
- golangci-lint は、コアのバインディングのうち、`import "C"` のファイル（`core.go`・`records.go`・`checkpoints.go`・`decide.go`・`salvage.go`・`write.go`・`compact.go`）も見るが、gosec と unused の報告は落とす（整数の型の変換と、使われない関数は、規則が確かめないので、コアの契約が範囲を決める値だけを変換し、レビューで見る）。
