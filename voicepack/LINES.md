# 5Row LIVE — danh sách câu thoại (voice pack)

Tạo tự động từ `voicepack/lines.json` bằng `python3 tools/gen_voicepack.py --write-md` — sửa câu trong file JSON, không sửa file này.

- **Giọng**: `nu` = giọng nữ ElevenLabs, `nam` = giọng nam ElevenLabs. Câu nói về người cầm **X** dùng giọng nữ,
  người cầm **O** dùng giọng nam; câu chung chia đều hai giọng.
- **Phần cố định** (trong “ngoặc kép”) = clip ElevenLabs tạo sẵn **một lần duy nhất** rồi dùng mãi; lúc live
  KHÔNG gọi ElevenLabs nữa (không phát sinh chi phí). Tên người xem KHÔNG dùng ElevenLabs.
- **Luật vào trận**: ai xếp **hạng 1** (điểm từ thả tim / chia sẻ / quà / follow) được đánh ván tiếp theo;
  trong lượt của mình thì comment tọa độ (vd. H8) để đánh.
- **Phần động**: `[tên]` `[tên X]` `[tên O]` `[các tên]` = tên người xem, đọc bằng TTS offline nhỏ chạy trên máy (Piper, miễn phí) lúc live;
  tên không đọc được / tục → clip “bạn mới”. `[ô cờ]` (vd. H8) = ghép clip chữ (A–O) + clip số (1–19) tạo sẵn.
- Mỗi tình huống có nhiều biến thể, chọn ngẫu nhiên và không lặp lại câu vừa nói.
- Chữ “5row” được gửi cho ElevenLabs là “five row”, “5row.online” là “five row chấm online”.

## Tổng số ký tự (ElevenLabs tính tiền theo ký tự)

| giọng | số câu | số clip | ký tự |
|---|---:|---:|---:|
| nam | 102 | 130 | 2747 |
| nu | 100 | 128 | 2658 |
| **tổng** | 202 | 258 | **5405** |

Ước tính: model `eleven_multilingual_v2` = 1 credit/ký tự → **~5405 credits** cho cả bộ (~$1.62 nếu tính $0.30/1k credits; nằm gọn trong gói Starter 30k credits/tháng). Model `eleven_flash_v2_5` / `eleven_turbo_v2_5` chỉ tốn 0.5 credit/ký tự. Tạo lại từng câu sẽ tốn thêm.

## Chào người mới vào live — `welcome` (6)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| welcome.01 | nu | Chào {name}! Thả tim, chia sẻ để leo lên hạng một và vào ván sau nha. | “Chào” + [tên] + “Thả tim, chia sẻ để leo lên hạng một và vào ván sau nha.” |
| welcome.02 | nam | Chào mừng {name} vào live! Ai xếp hạng một sẽ được đánh ván tiếp theo đó. | “Chào mừng” + [tên] + “vào live! Ai xếp hạng một sẽ được đánh ván tiếp theo đó.” |
| welcome.03 | nu | {name} tới rồi kìa! Thả tim để được cộng điểm, leo hạng vào đánh nhé. | [tên] + “tới rồi kìa! Thả tim để được cộng điểm, leo hạng vào đánh nhé.” |
| welcome.04 | nam | Xin chào {name}! Ở đây đánh cờ caro, ai đứng hạng một là vào trận kế tiếp. | “Xin chào” + [tên] + “Ở đây đánh cờ caro, ai đứng hạng một là vào trận kế tiếp.” |
| welcome.05 | nu | Hello {name}! Thả tim, chia sẻ, tặng quà để lên hạng một rồi vào chơi nhé. | “Hello” + [tên] + “Thả tim, chia sẻ, tặng quà để lên hạng một rồi vào chơi nhé.” |
| welcome.06 | nam | {name} ơi, vào đúng lúc lắm! Leo lên hạng một là ván sau tới lượt bạn. | [tên] + “ơi, vào đúng lúc lắm! Leo lên hạng một là ván sau tới lượt bạn.” |

## Nhắc chơi / quảng bá (định kỳ) — `promo` (6)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| promo.01 | nu | Ai xếp hạng một sẽ được đánh ván tiếp theo nhé mọi người! | “Ai xếp hạng một sẽ được đánh ván tiếp theo nhé mọi người!” |
| promo.02 | nam | Truy cập trang 5row.online để đánh ván tiếp theo nha! | “Truy cập trang five row chấm online để đánh ván tiếp theo nha!” |
| promo.03 | nu | Thả tim, chia sẻ để leo lên hạng một và vào ván sau nhé! | “Thả tim, chia sẻ để leo lên hạng một và vào ván sau nhé!” |
| promo.04 | nam | Cách chơi rất dễ: lên hạng một để vào trận, tới lượt thì comment tọa độ, ví dụ H8. | “Cách chơi rất dễ: lên hạng một để vào trận, tới lượt thì comment tọa độ, ví dụ hát tám.” |
| promo.05 | nu | Muốn đánh thêm thì truy cập 5row.online, chơi ngay trên trình duyệt nha. | “Muốn đánh thêm thì truy cập five row chấm online, chơi ngay trên trình duyệt nha.” |
| promo.06 | nam | Thả tim, chia sẻ, tặng quà đều được cộng điểm, hạng một được vào đánh trước! | “Thả tim, chia sẻ, tặng quà đều được cộng điểm, hạng một được vào đánh trước!” |

## Hạng 1 vào ván tiếp theo — `next_up` (5)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| next.01 | nu | {name} đang đứng hạng một, ván sau là của bạn nha! | [tên] + “đang đứng hạng một, ván sau là của bạn nha!” |
| next.02 | nam | Người tiếp theo vào bàn là {name}! Chuẩn bị nha. | “Người tiếp theo vào bàn là” + [tên] + “Chuẩn bị nha.” |
| next.03 | nu | {name} ơi, chuẩn bị nhé, bạn đánh ván tiếp theo đó. | [tên] + “ơi, chuẩn bị nhé, bạn đánh ván tiếp theo đó.” |
| next.04 | nam | Top một hiện tại là {name}, giữ vững hạng để vào trận kế tiếp nha! | “Top một hiện tại là” + [tên] + “giữ vững hạng để vào trận kế tiếp nha!” |
| next.05 | nu | Sẵn sàng chưa {name}? Hết ván này là tới bạn. | “Sẵn sàng chưa” + [tên] + “Hết ván này là tới bạn.” |

## Trận mới — `match_start` (5)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| start.01 | nam | Trận mới bắt đầu! {x} cầm X đi trước, {o} cầm O. | “Trận mới bắt đầu!” + [tên X] + “cầm X đi trước,” + [tên O] + “cầm O.” |
| start.02 | nu | Vào trận nào! {x} quân X, đấu với {o} quân O. | “Vào trận nào!” + [tên X] + “quân X, đấu với” + [tên O] + “quân O.” |
| start.03 | nam | Ván mới! {x} đi trước, đối thủ là {o}. Chúc hai bạn đánh hay! | “Ván mới!” + [tên X] + “đi trước, đối thủ là” + [tên O] + “Chúc hai bạn đánh hay!” |
| start.04 | nu | Bàn cờ đã sẵn sàng: {x} cầm X, {o} cầm O. Bắt đầu! | “Bàn cờ đã sẵn sàng:” + [tên X] + “cầm X,” + [tên O] + “cầm O. Bắt đầu!” |
| start.05 | nam | {x} gặp {o}! X đi trước nhé, mọi người cổ vũ nào. | [tên X] + “gặp” + [tên O] + “X đi trước nhé, mọi người cổ vũ nào.” |

## Đấu với máy (chỉ khi chờ 60 giây không có người thứ hai) — `vs_ai` (4)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| vsai.01 | nu | Chưa có đối thủ nên {name} sẽ đấu với máy nhé. Cố lên! | “Chưa có đối thủ nên” + [tên] + “sẽ đấu với máy nhé. Cố lên!” |
| vsai.02 | nam | {name} đấu với 5Row AI! Ai muốn vào thay máy thì leo lên hạng một nha. | [tên] + “đấu với five row AI! Ai muốn vào thay máy thì leo lên hạng một nha.” |
| vsai.03 | nu | Ván này {name} đánh với máy. Thắng được máy là xịn lắm đó! | “Ván này” + [tên] + “đánh với máy. Thắng được máy là xịn lắm đó!” |
| vsai.04 | nam | Máy vào sân! {name} thử sức với 5Row AI nào. | “Máy vào sân!” + [tên] + “thử sức với five row AI nào.” |

## Người thắng giữ ghế — `champion_stays` (5)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| champ.01 | nam | {o} giữ ghế nhà vua! Người thách đấu là {x}, đi trước nhé. | [tên O] + “giữ ghế nhà vua! Người thách đấu là” + [tên X] + “đi trước nhé.” |
| champ.02 | nu | Nhà vô địch {o} ở lại bảo vệ ngôi vương. {x} vào thách đấu! | “Nhà vô địch” + [tên O] + “ở lại bảo vệ ngôi vương.” + [tên X] + “vào thách đấu!” |
| champ.03 | nam | {o} vẫn ngồi đó chờ đối thủ. {x}, hạ được không nào? | [tên O] + “vẫn ngồi đó chờ đối thủ.” + [tên X] + “hạ được không nào?” |
| champ.04 | nu | Thắng thì ở lại! {o} đấu tiếp với {x}, X đi trước. | “Thắng thì ở lại!” + [tên O] + “đấu tiếp với” + [tên X] + “X đi trước.” |
| champ.05 | nam | {x} lên thách đấu {o}! Xem ai mới là cao thủ nào. | [tên X] + “lên thách đấu” + [tên O] + “Xem ai mới là cao thủ nào.” |

## Tới lượt (X = giọng nữ, O = giọng nam) — `your_turn` (8)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| turn.01 | nu | {name} ơi, tới lượt bạn rồi! | [tên] + “ơi, tới lượt bạn rồi!” |
| turn.02 | nu | Mời {name} đánh nước tiếp theo. | “Mời” + [tên] + “đánh nước tiếp theo.” |
| turn.03 | nu | Tới lượt X rồi, đánh đi nào! | “Tới lượt X rồi, đánh đi nào!” |
| turn.04 | nu | Bên X ơi, bạn chọn ô nào đây? | “Bên X ơi, bạn chọn ô nào đây?” |
| turn.05 | nam | {name} ơi, tới lượt bạn! | [tên] + “ơi, tới lượt bạn!” |
| turn.06 | nam | Mời {name} ra quân. | “Mời” + [tên] + “ra quân.” |
| turn.07 | nam | Tới lượt O, comment tọa độ để đánh nhé. | “Tới lượt O, comment tọa độ để đánh nhé.” |
| turn.08 | nam | Bên O đâu rồi, đánh tiếp nào! | “Bên O đâu rồi, đánh tiếp nào!” |

## Vừa đánh (đọc ô cờ) — `move_played` (6)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| move.01 | nu | X đánh {cell}. | “X đánh” + [ô cờ] |
| move.02 | nu | Quân X vào {cell}. | “Quân X vào” + [ô cờ] |
| move.03 | nu | Vừa đánh {cell}. | “Vừa đánh” + [ô cờ] |
| move.04 | nam | O đánh {cell}. | “O đánh” + [ô cờ] |
| move.05 | nam | Quân O vào {cell}. | “Quân O vào” + [ô cờ] |
| move.06 | nam | Nước đi {cell}. | “Nước đi” + [ô cờ] |

## Tọa độ sai — `invalid_move` (4)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| invalid.01 | nu | Tọa độ chưa đúng rồi, thử kiểu H8 nhé. | “Tọa độ chưa đúng rồi, thử kiểu hát tám nhé.” |
| invalid.02 | nu | Ô này không có trên bàn cờ, chọn ô khác nha. | “Ô này không có trên bàn cờ, chọn ô khác nha.” |
| invalid.03 | nam | Tọa độ không hợp lệ, gõ chữ rồi số, ví dụ H8 nhé. | “Tọa độ không hợp lệ, gõ chữ rồi số, ví dụ hát tám nhé.” |
| invalid.04 | nam | Không tìm thấy ô đó, kiểm tra lại giúp mình nha. | “Không tìm thấy ô đó, kiểm tra lại giúp mình nha.” |

## Ô đã có quân — `cell_taken` (4)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| taken.01 | nu | Ô đó có quân rồi, chọn ô khác nha! | “Ô đó có quân rồi, chọn ô khác nha!” |
| taken.02 | nu | {cell} đã có người đánh, thử ô khác nhé. | [ô cờ] + “đã có người đánh, thử ô khác nhé.” |
| taken.03 | nam | Ô này có quân rồi bạn ơi! | “Ô này có quân rồi bạn ơi!” |
| taken.04 | nam | {cell} có quân rồi, đổi ô khác nha. | [ô cờ] + “có quân rồi, đổi ô khác nha.” |

## Chưa tới lượt — `not_your_turn` (4)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| notturn.01 | nu | Chưa tới lượt bạn đâu, đợi chút nha! | “Chưa tới lượt bạn đâu, đợi chút nha!” |
| notturn.02 | nu | Bình tĩnh nào, đối thủ đang suy nghĩ. | “Bình tĩnh nào, đối thủ đang suy nghĩ.” |
| notturn.03 | nam | Khoan đã, chưa tới lượt bạn nhé. | “Khoan đã, chưa tới lượt bạn nhé.” |
| notturn.04 | nam | Đợi đối thủ đánh xong đã nha! | “Đợi đối thủ đánh xong đã nha!” |

## Sắp hết giờ — `timeout_warn` (4)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| warn.01 | nu | {name} ơi, sắp hết giờ rồi, đánh nhanh lên! | [tên] + “ơi, sắp hết giờ rồi, đánh nhanh lên!” |
| warn.02 | nu | Chỉ còn vài giây thôi, nhanh tay nào! | “Chỉ còn vài giây thôi, nhanh tay nào!” |
| warn.03 | nam | {name}, sắp hết giờ đó! | [tên] + “sắp hết giờ đó!” |
| warn.04 | nam | Đồng hồ sắp hết rồi, đánh ngay đi bạn ơi! | “Đồng hồ sắp hết rồi, đánh ngay đi bạn ơi!” |

## Thua vì hết giờ — `timeout_loss` (4)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| tlose.01 | nu | Hết giờ! {name} chưa kịp đánh rồi. | “Hết giờ!” + [tên] + “chưa kịp đánh rồi.” |
| tlose.02 | nu | Ôi, {name} để hết giờ mất rồi. | “Ôi,” + [tên] + “để hết giờ mất rồi.” |
| tlose.03 | nam | Hết thời gian! {name} bị xử thua ván này. | “Hết thời gian!” + [tên] + “bị xử thua ván này.” |
| tlose.04 | nam | Tiếc quá, {name} hết giờ rồi. | “Tiếc quá,” + [tên] + “hết giờ rồi.” |

## Thắng — `win` (6)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| win.01 | nu | Chúc mừng {name} chiến thắng! | “Chúc mừng” + [tên] + “chiến thắng!” |
| win.02 | nu | {name} thắng rồi! Quá đỉnh! | [tên] + “thắng rồi! Quá đỉnh!” |
| win.03 | nu | Xuất sắc! {name} giành chiến thắng ván này. | “Xuất sắc!” + [tên] + “giành chiến thắng ván này.” |
| win.04 | nam | {name} thắng! Mọi người thả tim chúc mừng nào! | [tên] + “thắng! Mọi người thả tim chúc mừng nào!” |
| win.05 | nam | Chiến thắng thuộc về {name}! | “Chiến thắng thuộc về” + [tên] |
| win.06 | nam | Đỉnh quá {name}! Xin một tràng pháo tay nào. | “Đỉnh quá” + [tên] + “Xin một tràng pháo tay nào.” |

## Thua (động viên) — `lose` (4)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| lose.01 | nu | {name} chơi hay lắm, ván sau gỡ lại nha! | [tên] + “chơi hay lắm, ván sau gỡ lại nha!” |
| lose.02 | nu | Không sao {name} ơi, leo lại hạng một để phục thù nhé. | “Không sao” + [tên] + “ơi, leo lại hạng một để phục thù nhé.” |
| lose.03 | nam | {name} đừng buồn, thua keo này ta bày keo khác! | [tên] + “đừng buồn, thua keo này ta bày keo khác!” |
| lose.04 | nam | Cảm ơn {name} đã chiến hết mình, thả tim leo hạng để đánh tiếp nha. | “Cảm ơn” + [tên] + “đã chiến hết mình, thả tim leo hạng để đánh tiếp nha.” |

## Hòa — `draw` (4)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| draw.01 | nam | Hòa rồi! Hai bạn ngang tài ngang sức. | “Hòa rồi! Hai bạn ngang tài ngang sức.” |
| draw.02 | nu | Kết quả hòa! Cả hai đều chơi rất chắc. | “Kết quả hòa! Cả hai đều chơi rất chắc.” |
| draw.03 | nam | Bất phân thắng bại! Ván sau phân định nhé. | “Bất phân thắng bại! Ván sau phân định nhé.” |
| draw.04 | nu | Hòa nhau rồi, gay cấn thật! | “Hòa nhau rồi, gay cấn thật!” |

## Cảm ơn thả tim (gộp nhiều tên) — `thanks_like` (8)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| like.01 | nu | Cảm ơn {names} đã thả tim nha! | “Cảm ơn” + [các tên] + “đã thả tim nha!” |
| like.02 | nam | Tim bay đầy màn hình, cảm ơn {names}! | “Tim bay đầy màn hình, cảm ơn” + [các tên] |
| like.03 | nu | {names}, cảm ơn những trái tim nhé! | [các tên] + “cảm ơn những trái tim nhé!” |
| like.04 | nam | Cảm ơn {names} đã thả tim ủng hộ! | “Cảm ơn” + [các tên] + “đã thả tim ủng hộ!” |
| like.05 | nu | Thả tim là được cộng điểm đó, cảm ơn {names}! | “Thả tim là được cộng điểm đó, cảm ơn” + [các tên] |
| like.06 | nam | Nhận được tim của {names} rồi, cảm ơn nhiều! | “Nhận được tim của” + [các tên] + “rồi, cảm ơn nhiều!” |
| like.07 | nam | Cảm ơn cả nhà đã thả tim liên tục nha! | “Cảm ơn cả nhà đã thả tim liên tục nha!” |
| like.08 | nu | Tim nhiều quá, cảm ơn mọi người! | “Tim nhiều quá, cảm ơn mọi người!” |

## Cảm ơn chia sẻ (gộp nhiều tên) — `thanks_share` (5)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| share.01 | nam | Cảm ơn {names} đã chia sẻ live! | “Cảm ơn” + [các tên] + “đã chia sẻ live!” |
| share.02 | nu | {names} vừa chia sẻ live, cảm ơn nhiều nha! | [các tên] + “vừa chia sẻ live, cảm ơn nhiều nha!” |
| share.03 | nam | Cảm ơn {names} đã lan tỏa phiên live này! | “Cảm ơn” + [các tên] + “đã lan tỏa phiên live này!” |
| share.04 | nu | Chia sẻ là được cộng điểm leo hạng, cảm ơn {names} nhé! | “Chia sẻ là được cộng điểm leo hạng, cảm ơn” + [các tên] + “nhé!” |
| share.05 | nam | Cảm ơn mọi người đã chia sẻ live nha! | “Cảm ơn mọi người đã chia sẻ live nha!” |

## Cảm ơn tặng quà — `thanks_gift` (5)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| gift.01 | nu | Cảm ơn {name} đã tặng quà! Điểm của bạn được cộng rồi nhé. | “Cảm ơn” + [tên] + “đã tặng quà! Điểm của bạn được cộng rồi nhé.” |
| gift.02 | nam | Wow, quà từ {name}! Cảm ơn bạn nhiều nha! | “Wow, quà từ” + [tên] + “Cảm ơn bạn nhiều nha!” |
| gift.03 | nu | {name} tặng quà kìa! Cảm ơn bạn đã ủng hộ. | [tên] + “tặng quà kìa! Cảm ơn bạn đã ủng hộ.” |
| gift.04 | nam | Cảm ơn món quà của {name}, trân trọng lắm! | “Cảm ơn món quà của” + [tên] + “trân trọng lắm!” |
| gift.05 | nu | Quà tới rồi! Cảm ơn {name} nhiều nhé. | “Quà tới rồi! Cảm ơn” + [tên] + “nhiều nhé.” |

## Cảm ơn follow — `follow` (4)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| follow.01 | nam | Cảm ơn {name} đã follow kênh! | “Cảm ơn” + [tên] + “đã follow kênh!” |
| follow.02 | nu | {name} vừa follow, chào mừng bạn vào nhà nha! | [tên] + “vừa follow, chào mừng bạn vào nhà nha!” |
| follow.03 | nam | Cảm ơn {name} đã theo dõi, ở lại đánh vài ván nhé! | “Cảm ơn” + [tên] + “đã theo dõi, ở lại đánh vài ván nhé!” |
| follow.04 | nu | Có thêm {name} follow rồi, cảm ơn bạn nhiều! | “Có thêm” + [tên] + “follow rồi, cảm ơn bạn nhiều!” |

## Khen tăng hạng — `rank_up` (6)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| rankup.01 | nu | {name} vừa tăng hạng, giỏi lắm! | [tên] + “vừa tăng hạng, giỏi lắm!” |
| rankup.02 | nam | Ồ, {name} vừa leo hạng kìa! | “Ồ,” + [tên] + “vừa leo hạng kìa!” |
| rankup.03 | nu | Chúc mừng {name} đã lên hạng trên bảng xếp hạng! | “Chúc mừng” + [tên] + “đã lên hạng trên bảng xếp hạng!” |
| rankup.04 | nam | {name} tăng hạng rồi! Giữ phong độ nhé. | [tên] + “tăng hạng rồi! Giữ phong độ nhé.” |
| rankup.05 | nu | Bảng xếp hạng vừa đổi, {name} đi lên kìa! | “Bảng xếp hạng vừa đổi,” + [tên] + “đi lên kìa!” |
| rankup.06 | nam | Tuyệt vời {name}, thứ hạng tăng rồi đó! | “Tuyệt vời” + [tên] + “thứ hạng tăng rồi đó!” |

## Vừa lên hạng 1 — `rank_top` (4)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| ranktop.01 | nam | {name} vừa lên hạng một! Ván sau là của bạn. | [tên] + “vừa lên hạng một! Ván sau là của bạn.” |
| ranktop.02 | nu | Top một mới: {name}! Chuẩn bị vào trận nha. | “Top một mới:” + [tên] + “Chuẩn bị vào trận nha.” |
| ranktop.03 | nam | {name} chiếm ngôi đầu bảng rồi! | [tên] + “chiếm ngôi đầu bảng rồi!” |
| ranktop.04 | nu | Đầu bảng đổi chủ! {name} đang đứng hạng một. | “Đầu bảng đổi chủ!” + [tên] + “đang đứng hạng một.” |

## Bàn trống — mời khách vào chơi (khi không có ai đánh) — `waiting` (8)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| wait.01 | nu | Bàn đang trống, thả tim, chia sẻ để lên hạng một và vào đánh ván đầu tiên nhé! | “Bàn đang trống, thả tim, chia sẻ để lên hạng một và vào đánh ván đầu tiên nhé!” |
| wait.02 | nam | Truy cập trang 5row.online để đánh ván tiếp theo nha! | “Truy cập trang five row chấm online để đánh ván tiếp theo nha!” |
| wait.03 | nu | Mời mọi người vào chơi cờ caro! Ai đứng hạng một sẽ được vào bàn. | “Mời mọi người vào chơi cờ caro! Ai đứng hạng một sẽ được vào bàn.” |
| wait.04 | nam | Bàn cờ đang chờ người chơi đầu tiên, thả tim để leo lên hạng một nào! | “Bàn cờ đang chờ người chơi đầu tiên, thả tim để leo lên hạng một nào!” |
| wait.05 | nu | Chưa có ai đánh cả, bạn muốn làm người mở màn không? Chia sẻ live để lên hạng nha. | “Chưa có ai đánh cả, bạn muốn làm người mở màn không? Chia sẻ live để lên hạng nha.” |
| wait.06 | nam | Mời các cao thủ vào bàn! Thả tim, chia sẻ, tặng quà đều được cộng điểm leo hạng. | “Mời các cao thủ vào bàn! Thả tim, chia sẻ, tặng quà đều được cộng điểm leo hạng.” |
| wait.07 | nu | Bàn cờ vẫn đang đợi, ai lên hạng một trước là được đánh trước nhé. | “Bàn cờ vẫn đang đợi, ai lên hạng một trước là được đánh trước nhé.” |
| wait.08 | nam | Ai muốn thử tài cờ caro thì leo lên hạng một nhé, mình đang chờ bạn đó! | “Ai muốn thử tài cờ caro thì leo lên hạng một nhé, mình đang chờ bạn đó!” |

## Ván bị hủy — `game_cancelled` (3)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| cancel.01 | nam | Ván này đã dừng lại, mình chuẩn bị ván mới nhé. | “Ván này đã dừng lại, mình chuẩn bị ván mới nhé.” |
| cancel.02 | nu | Trận đấu bị hủy rồi, ai xếp hạng một sẽ vào ván tiếp theo nha. | “Trận đấu bị hủy rồi, ai xếp hạng một sẽ vào ván tiếp theo nha.” |
| cancel.03 | nam | Ván cờ tạm dừng, cảm ơn mọi người đã chờ. | “Ván cờ tạm dừng, cảm ơn mọi người đã chờ.” |

## Nghỉ / tạm biệt — `goodbye` (4)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| bye.01 | nu | Mình nghỉ một chút nhé, mọi người vẫn có thể chơi tại 5row.online! | “Mình nghỉ một chút nhé, mọi người vẫn có thể chơi tại five row chấm online!” |
| bye.02 | nam | Cảm ơn cả nhà đã xem và đánh cờ cùng 5Row. Hẹn gặp lại! | “Cảm ơn cả nhà đã xem và đánh cờ cùng five row. Hẹn gặp lại!” |
| bye.03 | nu | Phiên live sắp kết thúc, cảm ơn mọi người rất nhiều! | “Phiên live sắp kết thúc, cảm ơn mọi người rất nhiều!” |
| bye.04 | nam | Tạm biệt mọi người, nhớ ghé 5row.online để luyện thêm nha! | “Tạm biệt mọi người, nhớ ghé five row chấm online để luyện thêm nha!” |

## Chữ cột A–O (cả 2 giọng) — `coord_letter` (30)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| letter.A | nu | A | “A” |
| letter.B | nu | B | “Bê” |
| letter.C | nu | C | “Xê” |
| letter.D | nu | D | “Đê” |
| letter.E | nu | E | “E” |
| letter.F | nu | F | “Ép” |
| letter.G | nu | G | “Giê” |
| letter.H | nu | H | “Hát” |
| letter.I | nu | I | “I” |
| letter.J | nu | J | “Gi” |
| letter.K | nu | K | “Ca” |
| letter.L | nu | L | “E lờ” |
| letter.M | nu | M | “Em mờ” |
| letter.N | nu | N | “En nờ” |
| letter.O | nu | O | “O” |
| letter.A | nam | A | “A” |
| letter.B | nam | B | “Bê” |
| letter.C | nam | C | “Xê” |
| letter.D | nam | D | “Đê” |
| letter.E | nam | E | “E” |
| letter.F | nam | F | “Ép” |
| letter.G | nam | G | “Giê” |
| letter.H | nam | H | “Hát” |
| letter.I | nam | I | “I” |
| letter.J | nam | J | “Gi” |
| letter.K | nam | K | “Ca” |
| letter.L | nam | L | “E lờ” |
| letter.M | nam | M | “Em mờ” |
| letter.N | nam | N | “En nờ” |
| letter.O | nam | O | “O” |

## Số hàng 1–19 (cả 2 giọng) — `coord_number` (38)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| num.1 | nu | 1 | “một” |
| num.2 | nu | 2 | “hai” |
| num.3 | nu | 3 | “ba” |
| num.4 | nu | 4 | “bốn” |
| num.5 | nu | 5 | “năm” |
| num.6 | nu | 6 | “sáu” |
| num.7 | nu | 7 | “bảy” |
| num.8 | nu | 8 | “tám” |
| num.9 | nu | 9 | “chín” |
| num.10 | nu | 10 | “mười” |
| num.11 | nu | 11 | “mười một” |
| num.12 | nu | 12 | “mười hai” |
| num.13 | nu | 13 | “mười ba” |
| num.14 | nu | 14 | “mười bốn” |
| num.15 | nu | 15 | “mười lăm” |
| num.16 | nu | 16 | “mười sáu” |
| num.17 | nu | 17 | “mười bảy” |
| num.18 | nu | 18 | “mười tám” |
| num.19 | nu | 19 | “mười chín” |
| num.1 | nam | 1 | “một” |
| num.2 | nam | 2 | “hai” |
| num.3 | nam | 3 | “ba” |
| num.4 | nam | 4 | “bốn” |
| num.5 | nam | 5 | “năm” |
| num.6 | nam | 6 | “sáu” |
| num.7 | nam | 7 | “bảy” |
| num.8 | nam | 8 | “tám” |
| num.9 | nam | 9 | “chín” |
| num.10 | nam | 10 | “mười” |
| num.11 | nam | 11 | “mười một” |
| num.12 | nam | 12 | “mười hai” |
| num.13 | nam | 13 | “mười ba” |
| num.14 | nam | 14 | “mười bốn” |
| num.15 | nam | 15 | “mười lăm” |
| num.16 | nam | 16 | “mười sáu” |
| num.17 | nam | 17 | “mười bảy” |
| num.18 | nam | 18 | “mười tám” |
| num.19 | nam | 19 | “mười chín” |

## Thay cho tên không đọc được (cả 2 giọng) — `name_generic` (2)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| name.generic | nu | bạn mới | “bạn mới” |
| name.generic | nam | bạn mới | “bạn mới” |

## Tên máy (cả 2 giọng) — `name_ai` (2)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| name.ai | nu | 5Row AI | “five row AI” |
| name.ai | nam | 5Row AI | “five row AI” |

## Nối danh sách tên (cả 2 giọng) — `join` (4)

| id | giọng | câu | ghép khi phát |
|---|---|---|---|
| join.and | nu | và | “và” |
| join.others | nu | và mọi người | “và mọi người” |
| join.and | nam | và | “và” |
| join.others | nam | và mọi người | “và mọi người” |
