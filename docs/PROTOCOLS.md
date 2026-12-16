<a id="ru"></a>

**Русский** · [English](#eng)

# Протоколы и «конвертер»

**Разделы:** [Как устроена программа](#как-устроена-программа) ·
[Протоколы](#протоколы) · [Автоопределение](#автоопределение) ·
[Поиск блоков](#поиск-блоков) · [J1708 / J1587](#sae-j1708--j1587) ·
[J1939 через ELM327](#j1939-и-монитор-can-через-elm327) ·
[Мотоциклы Honda](#мотоциклы-honda) ·
[Что конвертируется](#что-конвертируется-а-что-нет) ·
[Мост ELM327](#мост-elm327)

---

## Как устроена программа

```
 адаптер          KKL · ELM327 · J2534 · slcan · PCAN · Kvaser · SocketCAN · RP1210 · Ethernet
    │
 физическая линия  K-Line (ISO 9141) · CAN · J1850 · J1708 · Ethernet
    │
 транспорт        K-Line: KWP2000-кадры, ISO 9141-2, Микас, KW1281, кадры Honda
                  CAN: ISO-TP (ISO 15765-2), VW TP 2.0, J1939 BAM
                  J1708: сообщения MID + PID, многосекционные параметры
                  Ethernet: DoIP (ISO 13400), BMW HSFZ
    │
 канал            Send / Recv: «запрос — ответ» с ожиданием 0x78 и повторами
    │
 прикладной       OBD-II (SAE J1979, J1979-2) · KWP2000 (ISO 14230-3) · UDS (ISO 14229)
 протокол         Микас / Январь-4 · KW1281 · J1939 (сообщения DM) · J1587 · Honda PGM-FI
    │
 блок управления  описание из JSON: адреса, запросы, формулы, коды
    │
 интерфейс        окно программы · командная строка · мост ELM327
```

Каждый уровень знает только соседей. Поэтому, например, обработчик OBD-II
один и тот же для K-Line, J1850, CAN и Ethernet, а описание блока Январь-7.2
работает через KKL-кабель, ELM327 и J2534 без изменений.

## Протоколы

| Протокол | Где встречается | Статус | Через какие адаптеры |
|---|---|---|---|
| SAE J1979 / ISO 15031 (OBD-II, EOBD) | все автомобили с 1996–2004 года | ✓ | все |
| ISO 9141-2 (K-Line, 10400 бод, 5-бодовая инициализация) | европейские и азиатские машины до ~2008 | ✓ | KKL, ELM327, J2534 |
| ISO 14230 (KWP2000) на K-Line | ВАЗ/ГАЗ/УАЗ, многие европейские машины | ✓ | KKL, ELM327, J2534 |
| ISO 15765-2 / -4 (CAN, 11 и 29 бит, 250 / 500 кбит/с) | все машины с ~2008 года | ✓ | ELM327, J2534, slcan, PCAN, Kvaser, SocketCAN |
| ISO 14229 (UDS) | современные блоки | ✓ | CAN-адаптеры, J2534, ELM327, DoIP, HSFZ |
| SAE J1850 PWM и VPW | Ford, GM, Chrysler до ~2008 | ✓ только OBD-II | ELM327, J2534 |
| Ранний протокол Микас-5.4/7.1, Январь-4 | ГАЗ, УАЗ, ВАЗ 1990-х — начала 2000-х | ✓ | KKL |
| VW KW1281 | VW, Audi, Seat, Skoda до ~2005 | ✓ | KKL |
| VW TP 2.0 (KWP2000 по CAN) | VAG 2004–2012 | экспериментально | J2534, slcan, PCAN, Kvaser, SocketCAN |
| SAE J1939 | грузовики, автобусы, тракторы | ✓ | CAN-адаптеры, J2534, RP1210; ELM327 — экспериментально |
| ISO 13400 (DoIP) | машины с диагностикой по Ethernet | ✓ (проверено на симуляторе) | кабель OBD–RJ45 |
| BMW HSFZ | BMW серий F, G, I | ✓ (проверено на симуляторе) | ENET-кабель |
| L-Line | инициализация на части старых машин | ✓ | кабели K+L (через RTS) |
| CAN FD (ISO 11898-1:2015, ISO-TP до 64 байт в кадре) | новые машины, примерно с 2020 года | ✓ UDS (проверено на симуляторе) | PCAN-USB FD, CANable 2.0, SocketCAN с FD |
| SAE J1979 режим 06 (результаты самопроверок) | машины с OBD-II на CAN | ✓ | все, что умеют OBD-II по CAN |
| SAE J1979 режим 09 (VIN, калибровки, CVN, IUMPR, ESN, номер одобрения типа) | машины с OBD-II | ✓ | все |
| SAE J1979-2 (OBD on UDS) | машины 2027 модельного года и новее (США), затем и другие | ✓ (проверено на симуляторе) | CAN-адаптеры, J2534, ELM327 |
| SAE J1939-73: DM1, DM2, DM3, DM11, DM4, DM5, DM6, DM19, DM20, DM21, DM28 | грузовики, автобусы, тракторы | ✓ (DM4–DM28 проверены на симуляторе) | CAN-адаптеры, J2534, RP1210 |
| Suzuki SDS (KWP2000 на K-Line, адрес 0x12) | мотоциклы Suzuki примерно 2001–2016 годов | экспериментально | KKL + переходник |
| Kawasaki KDS (KWP2000 на K-Line, адрес 0x11, сеанс 10 80) | мотоциклы Kawasaki примерно 2004–2015 годов | экспериментально | KKL + переходник |
| SAE J1708 / J1587 (MID, PID, коды, VIN) | грузовики и автобусы примерно 1990–2007 | экспериментально | RP1210 |
| Honda PGM-FI (свой протокол на K-Line, 10400 бод) | мотоциклы Honda примерно 2001–2020 | экспериментально | KKL + переходник |
| Монитор шины CAN (прослушивание AT MA) | любая шина CAN | экспериментально | ELM327 (только прослушивание) |
| Yamaha | мотоциклы | ✕ | — |
| GM ALDL (160 и 8192 бод) | GM до 1996 | ✕ | — |
| Chrysler SCI, CCD | Chrysler до ~2004 | ✕ | — |
| Nissan Consult, Subaru SSM, Mitsubishi MUT | фирменные протоколы | ✕ | — |
| FlexRay, MOST, LIN | внутренние шины машины | ✕ | см. ниже |
| ISO 22900 (MVCI, D-PDU API) | дилерские интерфейсы | ✕ | — |

FlexRay, MOST и LIN — внутренние шины: диагностический разъём к ним не
подключён, а блоки на них отвечают через шлюз по CAN или Ethernet. Поэтому для
диагностики эти шины обычно и не нужны. Chrysler PCI — это J1850 VPW, Ford
SCP — J1850 PWM: OBD-II по ним работает.

## Автоопределение

Профиль «автоматически» перебирает варианты в таком порядке:

- **K-Line кабель:** OBD-II по ISO 14230-4 → OBD-II по ISO 9141-2 (5 бод) →
  KWP2000 по адресу 0x10 с быстрой инициализацией → ранний протокол Микас
  (9600 бод) → VW KW1281.
- **ВАЗ / ГАЗ / УАЗ — автоматически:** KWP2000 (0x10) → Микас → OBD-II.
- **Мотоциклы, кабель KKL:** Suzuki SDS (0x12) → Kawasaki KDS (0x11) → Honda
  PGM-FI (импульс 70 мс) → OBD-II по K-Line. Через ELM327: OBD-II → Suzuki →
  Kawasaki (Honda через ELM327 недоступна).
- **CAN-адаптеры:** 500 кбит/с, затем 250 кбит/с (для J1939 — наоборот);
  OBD-II с 11-битными, затем 29-битными идентификаторами — сначала
  классический (SAE J1979), затем OBD on UDS (SAE J1979-2); затем
  прослушивание J1939.
- **J2534:** CAN → K-Line (ISO 14230, ISO 9141) → J1850 VPW и PWM.
- **ELM327:** протокол выбирает сам адаптер (ATSP0); если машина не отвечает
  на классический OBD-II, программа пробует OBD on UDS по протоколам CAN 6–9
  (11 и 29 бит, 500 и 250 кбит/с). Профиль J1939 — 250, затем 500 кбит/с;
  монитор CAN — 500, затем 250 кбит/с.

Каждый шаг виден в «Ходе подключения» и в журнале.

## Поиск блоков

Подключение находит блоки, которые отвечают на запросы OBD-II или на адрес
профиля. Остальные блоки — АБС, подушки безопасности, приборы, кузовные —
находит кнопка «Найти блоки» на странице «Все блоки» (нужен CAN-адаптер).

1. **11-битные адреса.** Каждому адресу из списка посылается TesterPresent
   (`3E 00`): запрос только подтверждает связь и ничего в блоке не меняет.
   Ответ ждётся на идентификаторе, который принят у производителей с этой
   схемой адресов:

   | Схема | Запрос → ответ |
   |---|---|
   | ISO 15765-4 (блоки, влияющие на токсичность) | `7E0`–`7E7` → +8 |
   | Toyota, Lexus, Subaru; Hyundai, Kia; Ford, Mazda | запрос → +8 (`7B0`→`7B8`, `7D1`→`7D9`, `760`→`768`…) |
   | Концерн VW (блоки UDS) | запрос → +`6A` (`713`→`77D`, `715`→`77F`…) |
   | Nissan, Renault, Dacia, Lada на платформах Renault | запрос → +`20` (`740`→`760`…) |

2. **29-битные адреса.** Запросы `18DA{TA}F1` уходят подряд на все адреса
   0–255 (кроме F1 — адреса программы), ответы ждутся на `18DAF1{TA}`.
3. **Протокол и имя.** Ответивший блок программа спрашивает «сколько кодов»
   по UDS (`19 01 FF`), иначе по KWP2000 (`18 00 FF 00`); имя — из
   идентификатора `F197`. Блоки, которые программа уже знает, второй раз не
   добавляются.

Один и тот же адрес у разных марок значит разные блоки, поэтому название по
адресу («АБС», «Подушки безопасности») — только подсказка: что это за блок на
самом деле, говорит его собственная идентификация.

## SAE J1708 / J1587

Шина старых грузовиков и автобусов (примерно 1990–2007): двухпроводная линия
на 9600 бод. Сообщение — номер блока (MID), параметры (номер PID и данные) и
контрольная сумма. Программа работает с ней через адаптеры RP1210 (профиль
«Старые грузовики и автобусы - SAE J1708 / J1587»), не проверено на
грузовике:

- слушает шину и находит блоки по MID: двигатель (128), коробка (130),
  тормоза (136), приборы (140) и другие — с названиями из таблиц стандарта;
- коды неисправностей (PID 194), активные и неактивные: какой параметр (PID)
  или узел (SID) и вид неисправности (FMI), с названиями на русском и
  английском;
- параметры, которые блоки передают сами, и запросы остальных (PID 0 и 128):
  обороты, температуры, давления, скорость, напряжение;
- VIN (PID 237), идентификация узлов (PID 243), версия ПО (PID 234), пробег и
  моточасы; длинные значения собираются из секций (PID 192);
- стирание кодов (PID 195), подтверждение блока (PID 196).

Запросы к противоугонной системе и иммобилайзеру (PID 221, 222, 224)
программа не отправляет, а терминал их не принимает.

## J1939 и монитор CAN через ELM327

ELM327 — не CAN-адаптер, но умеет слушать шину (AT MA) и у него есть
протокол SAE J1939 (ATSP A, 250 кбит/с). Программа пользуется этим так
(не проверено на реальной машине):

- Прослушивание идёт непрерывно; адаптер при этом молчит (CSM1: не
  подтверждает кадры и не шлёт кадров ошибки).
- Запрос (DM2, VIN, моточасы, стирание DM3/DM11) прерывает прослушивание
  пробелом, отправляется самим адаптером (`ATSH EA dd F9`, номер PGN), ответ
  из нескольких кадров адаптер собирает сам. Затем прослушивание продолжается.
- 500 кбит/с — через пользовательскую скорость (`ATPB 42 01`, `ATSP B`); без
  неё — протоколы ISO 15765 с 29-битными идентификаторами, но только для
  прослушивания.
- Монитор CAN — пользовательский протокол с обеими длинами идентификаторов
  (`ATPB E0 xx`) или протоколы 6 и 8; только прослушивание.
- BUFFER FULL значит, что адаптер не успел передать кадры: программа сразу
  слушает снова и пишет об этом в журнал один раз.

Возврат каретки нельзя использовать для остановки: одиночный CR повторяет
последнюю команду ELM327, поэтому программа останавливает прослушивание
пробелом.

## Мотоциклы Honda

Honda не публиковала протокол PGM-FI; он известен по работам энтузиастов
(проект HondaECU, заметки Honda_Keihin_KLine_Protocol, форум Arduino). Всё
ниже на мотоцикле ещё не проверено.

- K-Line, 10400 бод. Пробуждение: линия 70 мс в нуле и 130 мс в единице,
  затем кадр `FE 04 72 8C` (ответ `0E 04 72 7C` бывает не у всех блоков) и
  начало сеанса `72 05 00 F0 99` → `02 04 00 FA`.
- Кадр: тип (`72` — от программы, `02` — от блока), длина всего кадра,
  данные, контрольная сумма (все байты кадра в сумме дают 0).
- Таблицы: `71 tt` → `71 tt` и данные. Таблицы 10 и 11 устроены одинаково:
  обороты, датчик дросселя (напряжение и %), температуры охлаждающей
  жидкости и воздуха, давление во впуске, напряжение, скорость, время
  впрыска. Таблица D1 — нейтраль, сцепление, подножка. Масштаб открытия
  дросселя и времени впрыска не установлен — они помечены.
- Ошибки: страницы `74 pp` (есть сейчас) и `73 pp` (были раньше), коды вида
  «7-2» (основной и дополнительный номер; лампа мигает основным).
- Стирание: `60 03` — по описаниям энтузиастов, не проверено.
- Блок засыпает без запросов; программа будит его снова сама.

Запросы, которые пишут, стирают или читают прошивку и снимают защиту блока
(`27`, `7D`, `7E`, `82`, режим записи `00 F1`), программа не отправляет, а
терминал их не принимает. ELM327 не умеет импульс 70 мс, поэтому нужен кабель
KKL.

## Что конвертируется, а что нет

**Конвертируется — программно:**

1. **Один протокол поверх разных линий.** KWP2000 — по K-Line или по CAN (VW
   TP 2.0); OBD-II — по пяти физическим линиям; UDS — по CAN или Ethernet.
   Программа делает это сама: выше канала код один.
2. **Разные блоки — в один вид.** Ошибки Микас, KWP2000, UDS, KW1281 и J1939
   показываются одной таблицей; параметры — в одних единицах с одинаковыми
   графиками; всё попадает в один журнал. У блоков UDS к коду читаются
   снимки (`19 03`, `19 04`) и расширенные данные (`19 06`); длина данных
   неизвестного идентификатора узнаётся его чтением (`22`).
3. **Блок без OBD-II — в OBD-II автомобиль** для сторонних приложений: см.
   [мост ELM327](#мост-elm327).

**Не конвертируется — нужна железка:**

- **K-Line ↔ CAN.** Это разные провода (K-Line — одна линия до +12 В, CAN —
  дифференциальная пара 2,5 В ± 1 В) и разные микросхемы в адаптере. Кабель
  KKL физически не может принять кадр CAN, а CAN-адаптер не может «выдать»
  K-Line. Блок на K-Line не появится на шине CAN без отдельного шлюза.
- **Закрытые адаптеры.** Если производитель зашифровал протокол между
  программой и адаптером, перевести его нельзя — см.
  [ADAPTERS.md](ADAPTERS.md).

Иначе говоря: программа переводит между **протоколами** на любом адаптере,
который физически подключён к нужной **линии**.

## Мост ELM327

Многие программы и приложения понимают только ELM327. Мост делает из
текущего подключения сетевой ELM327 (как Wi-Fi адаптер): **Настройки → Мост
ELM327 → Запустить** или `udt bridge`. В приложении выберите Wi-Fi ELM327 и
укажите адрес компьютера и порт (по умолчанию 35000).

- Если машина сама говорит на OBD-II, запросы проходят насквозь.
- Если нет (Микас, Январь, KW1281), программа строит ответы OBD-II из
  параметров блока: температура охлаждающей жидкости → PID 05, обороты →
  PID 0C, напряжение → PID 42 и так далее — по полю `obd` в описании блока.
- Число ошибок и лампа MIL передаются через PID 01; режим 04 стирает ошибки.
- Коды, у которых нет аналога SAE (например, трёхзначные коды Микас), в
  режиме 03 не передаются — их видно только в самой программе.

---
---

<a id="eng"></a>

[Русский](#ru) · **English**

# Protocols and the "converter"

## How the program is built

```
 adapter           KKL · ELM327 · J2534 · slcan · PCAN · Kvaser · SocketCAN · RP1210 · Ethernet
    │
 physical line     K-Line (ISO 9141) · CAN · J1850 · J1708 · Ethernet
    │
 transport         K-Line: KWP2000 frames, ISO 9141-2, Микас, KW1281, Honda frames
                   CAN: ISO-TP (ISO 15765-2), VW TP 2.0, J1939 BAM
                   J1708: MID + PID messages, multisection parameters
                   Ethernet: DoIP (ISO 13400), BMW HSFZ
    │
 channel           Send / Recv: request and response, waiting on 0x78, retries
    │
 application       OBD-II (SAE J1979, J1979-2) · KWP2000 (ISO 14230-3) · UDS (ISO 14229)
 protocol          Микас / Январь-4 · KW1281 · J1939 (DM messages) · J1587 · Honda PGM-FI
    │
 control unit      JSON description: addresses, requests, formulas, codes
    │
 interface         program window · command line · ELM327 bridge
```

Each layer only knows its neighbours. That is why the OBD-II handler is the
same for K-Line, J1850, CAN and Ethernet, and why the Январь-7.2 description
works through a KKL cable, an ELM327 and a J2534 interface unchanged.

## Protocols

| Protocol | Where | Status | Through which adapters |
|---|---|---|---|
| SAE J1979 / ISO 15031 (OBD-II, EOBD) | every car since 1996–2004 | ✓ | all |
| ISO 9141-2 (K-Line, 10400 baud, 5-baud init) | European and Asian cars until ~2008 | ✓ | KKL, ELM327, J2534 |
| ISO 14230 (KWP2000) on K-Line | VAZ/GAZ/UAZ, many European cars | ✓ | KKL, ELM327, J2534 |
| ISO 15765-2 / -4 (CAN, 11 and 29 bit, 250 / 500 kbit/s) | every car since ~2008 | ✓ | ELM327, J2534, slcan, PCAN, Kvaser, SocketCAN |
| ISO 14229 (UDS) | modern control units | ✓ | CAN adapters, J2534, ELM327, DoIP, HSFZ |
| SAE J1850 PWM and VPW | Ford, GM, Chrysler until ~2008 | ✓ OBD-II only | ELM327, J2534 |
| Early Микас-5.4/7.1, Январь-4 protocol | GAZ, UAZ, VAZ of the 1990s and early 2000s | ✓ | KKL |
| VW KW1281 | VW, Audi, Seat, Skoda until ~2005 | ✓ | KKL |
| VW TP 2.0 (KWP2000 on CAN) | VAG 2004–2012 | experimental | J2534, slcan, PCAN, Kvaser, SocketCAN |
| SAE J1939 | trucks, buses, tractors | ✓ | CAN adapters, J2534, RP1210; ELM327 — experimental |
| ISO 13400 (DoIP) | cars with Ethernet diagnostics | ✓ (simulator-tested) | OBD–RJ45 cable |
| BMW HSFZ | BMW F, G, I series | ✓ (simulator-tested) | ENET cable |
| L-Line | initialisation on some older cars | ✓ | K+L cables (through RTS) |
| CAN FD (ISO 11898-1:2015, ISO-TP with up to 64 bytes per frame) | new cars, from about 2020 | ✓ UDS (simulator-tested) | PCAN-USB FD, CANable 2.0, SocketCAN with FD |
| SAE J1979 service 06 (on-board test results) | OBD-II cars on CAN | ✓ | every adapter that does OBD-II on CAN |
| SAE J1979 service 09 (VIN, calibrations, CVN, IUMPR, ESN, type approval number) | OBD-II cars | ✓ | all |
| SAE J1979-2 (OBD on UDS) | model year 2027 and later (USA), then others | ✓ (simulator-tested) | CAN adapters, J2534, ELM327 |
| SAE J1939-73: DM1, DM2, DM3, DM11, DM4, DM5, DM6, DM19, DM20, DM21, DM28 | trucks, buses, tractors | ✓ (DM4–DM28 simulator-tested) | CAN adapters, J2534, RP1210 |
| Suzuki SDS (KWP2000 on K-Line, address 0x12) | Suzuki motorcycles of about 2001–2016 | experimental | KKL + adapter cable |
| Kawasaki KDS (KWP2000 on K-Line, address 0x11, session 10 80) | Kawasaki motorcycles of about 2004–2015 | experimental | KKL + adapter cable |
| SAE J1708 / J1587 (MID, PID, codes, VIN) | trucks and buses of about 1990–2007 | experimental | RP1210 |
| Honda PGM-FI (its own protocol on K-Line, 10400 baud) | Honda motorcycles of about 2001–2020 | experimental | KKL + adapter cable |
| CAN bus monitor (listening with AT MA) | any CAN bus | experimental | ELM327 (listening only) |
| Yamaha | motorcycles | ✕ | — |
| GM ALDL (160 and 8192 baud) | GM before 1996 | ✕ | — |
| Chrysler SCI, CCD | Chrysler until ~2004 | ✕ | — |
| Nissan Consult, Subaru SSM, Mitsubishi MUT | brand protocols | ✕ | — |
| FlexRay, MOST, LIN | in-vehicle buses | ✕ | see below |
| ISO 22900 (MVCI, D-PDU API) | dealer interfaces | ✕ | — |

FlexRay, MOST and LIN are internal buses: the diagnostic connector is not
wired to them, and their control units answer through a gateway over CAN or
Ethernet, so diagnostics rarely needs them. Chrysler PCI is J1850 VPW and Ford
SCP is J1850 PWM: OBD-II works over them.

## Auto-detection

The "automatic" profile tries, in this order:

- **K-Line cable:** OBD-II on ISO 14230-4 → OBD-II on ISO 9141-2 (5 baud) →
  KWP2000 at address 0x10 with fast init → the early Микас protocol
  (9600 baud) → VW KW1281.
- **VAZ / GAZ / UAZ — automatic:** KWP2000 (0x10) → Микас → OBD-II.
- **Motorcycles, KKL cable:** Suzuki SDS (0x12) → Kawasaki KDS (0x11) → Honda
  PGM-FI (70 ms pulse) → OBD-II on K-Line. Through an ELM327: OBD-II →
  Suzuki → Kawasaki (Honda cannot be reached through an ELM327).
- **CAN adapters:** 500 kbit/s, then 250 kbit/s (the other way round for
  J1939); OBD-II with 11-bit, then 29-bit identifiers — the classic one
  (SAE J1979) first, then OBD on UDS (SAE J1979-2); then listening for
  J1939.
- **J2534:** CAN → K-Line (ISO 14230, ISO 9141) → J1850 VPW and PWM.
- **ELM327:** the adapter picks the protocol itself (ATSP0); when the car
  does not answer classic OBD-II, the program tries OBD on UDS on the CAN
  protocols 6–9 (11 and 29 bit, 500 and 250 kbit/s). The J1939 profile tries
  250, then 500 kbit/s; the CAN monitor 500, then 250 kbit/s.

Every step shows up in the connection progress and in the journal.

## Finding units

A connection finds the units that answer OBD-II requests or the address of
the profile. The others — ABS, airbag, instruments, body units — are found by
"Find units" on the All units page (a CAN adapter is needed).

1. **11-bit addresses.** Every address of the list gets a TesterPresent
   (`3E 00`): the request only confirms the link and changes nothing in a
   unit. The answer is expected on the identifier used by the makers of that
   addressing scheme:

   | Scheme | Request → answer |
   |---|---|
   | ISO 15765-4 (emission-related units) | `7E0`–`7E7` → +8 |
   | Toyota, Lexus, Subaru; Hyundai, Kia; Ford, Mazda | request → +8 (`7B0`→`7B8`, `7D1`→`7D9`, `760`→`768`…) |
   | VW group (UDS units) | request → +`6A` (`713`→`77D`, `715`→`77F`…) |
   | Nissan, Renault, Dacia, Lada on Renault platforms | request → +`20` (`740`→`760`…) |

2. **29-bit addresses.** Requests `18DA{TA}F1` go out back to back to every
   address 0–255 (except F1, the program's own), answers are expected on
   `18DAF1{TA}`.
3. **Protocol and name.** A unit that answered is asked "how many codes" in
   UDS (`19 01 FF`), otherwise in KWP2000 (`18 00 FF 00`); its name comes from
   identifier `F197`. Units the program already knows are not added twice.

One address means different units on different makes, so the name from the
address ("ABS", "Airbag") is only a hint: what the unit really is comes from
its own identification.

## SAE J1708 / J1587

The bus of older trucks and buses (about 1990–2007): a two-wire line at 9600
baud. A message is the number of the unit (MID), parameters (a PID and its
data) and a checksum. The program uses it through RP1210 adapters (the
"Older trucks and buses - SAE J1708 / J1587" profile); not yet tried on a
truck:

- it listens to the bus and finds the units by their MID: engine (128),
  transmission (130), brakes (136), instruments (140) and others — named
  from the tables of the standard;
- trouble codes (PID 194), active and inactive: which parameter (PID) or
  part (SID) and the failure mode (FMI), named in English and Russian;
- the values the units broadcast, and requests for the others (PIDs 0 and
  128): engine speed, temperatures, pressures, speed, voltage;
- VIN (PID 237), component identification (PID 243), software (PID 234),
  distance and engine hours; long values are put together from their
  sections (PID 192);
- clearing the codes (PID 195), confirmed by the unit (PID 196).

The program never sends requests to the anti-theft system or the immobiliser
(PIDs 221, 222, 224), and the terminal refuses them.

## J1939 and the CAN monitor through an ELM327

An ELM327 is not a CAN adapter, but it can listen to the bus (AT MA) and it
has an SAE J1939 protocol (ATSP A, 250 kbit/s). The program uses that this
way (not yet tried on a real vehicle):

- It listens all the time; the adapter stays silent (CSM1: it neither
  acknowledges frames nor sends error frames).
- A request (DM2, VIN, engine hours, clearing with DM3/DM11) stops the
  listening with a space, is sent by the adapter itself (`ATSH EA dd F9`,
  the PGN number), and the adapter puts a multi-frame answer together
  itself. Then the listening goes on.
- 500 kbit/s goes through a user-defined rate (`ATPB 42 01`, `ATSP B`);
  without one, the ISO 15765 protocols with 29-bit identifiers, but for
  listening only.
- The CAN monitor uses a user-defined protocol with both identifier lengths
  (`ATPB E0 xx`) or protocols 6 and 8; listening only.
- BUFFER FULL means the adapter could not pass the frames on in time: the
  program listens again at once and notes it in the journal once.

A carriage return cannot stop the listening: a lone CR repeats the last
ELM327 command, so the program stops it with a space.

## Honda motorcycles

Honda never published the PGM-FI protocol; it is known from enthusiasts'
work (the HondaECU project, the Honda_Keihin_KLine_Protocol notes, the
Arduino forum). Nothing below has been tried on a motorcycle yet.

- K-Line, 10400 baud. Wake-up: the line low for 70 ms and high for 130 ms,
  then the frame `FE 04 72 8C` (not every unit answers `0E 04 72 7C`) and
  the start of the session `72 05 00 F0 99` → `02 04 00 FA`.
- A frame: type (`72` from the program, `02` from the unit), the length of
  the whole frame, the data, a checksum (all bytes of a frame add up to 0).
- Tables: `71 tt` → `71 tt` and the data. Tables 10 and 11 share one
  layout: engine speed, the throttle sensor (voltage and %), coolant and
  intake air temperatures, manifold pressure, voltage, speed, injection
  time. Table D1 holds the neutral, clutch and side stand switches. The
  scale of the throttle opening and of the injection time is not known for
  sure — they are marked.
- Codes: pages `74 pp` (present now) and `73 pp` (stored before), codes like
  "7-2" (main and sub code; the lamp blinks the main one).
- Clearing: `60 03` — from enthusiasts' descriptions, not verified.
- The unit falls asleep without requests; the program wakes it up again by
  itself.

Requests that write, erase or read the firmware or unlock the unit (`27`,
`7D`, `7E`, `82`, the write mode `00 F1`) are never sent, and the terminal
refuses them. An ELM327 cannot make the 70 ms pulse, so a KKL cable is
needed.

## What converts and what does not

**Converts — in software:**

1. **One protocol over different lines.** KWP2000 over K-Line or over CAN (VW
   TP 2.0); OBD-II over five physical lines; UDS over CAN or Ethernet. The
   program does this by itself: above the channel the code is the same.
2. **Different control units into one view.** Микас, KWP2000, UDS, KW1281 and
   J1939 codes share one table; values share units and charts; everything
   goes into one journal. For UDS units the snapshots (`19 03`, `19 04`) and
   extended data (`19 06`) of a code are read too; the data length of an
   unknown identifier is learnt by reading it (`22`).
3. **A unit without OBD-II into an OBD-II car** for third-party apps: see the
   [ELM327 bridge](#elm327-bridge).

**Does not convert — needs hardware:**

- **K-Line ↔ CAN.** These are different wires (K-Line is a single line up to
  +12 V, CAN a differential pair at 2.5 V ± 1 V) and different chips in the
  adapter. A KKL cable physically cannot receive a CAN frame, and a CAN
  adapter cannot drive a K-Line. A K-Line control unit will not appear on a
  CAN bus without a separate gateway.
- **Locked adapters.** If the maker encrypted the protocol between its
  software and the adapter, there is nothing to translate — see
  [ADAPTERS.md](ADAPTERS.md).

In short: the program translates between **protocols** on any adapter that
is physically connected to the right **line**.

## ELM327 bridge

Many programs and apps understand only an ELM327. The bridge turns the
current connection into a network ELM327 (like a Wi-Fi adapter): **Settings →
ELM327 bridge → Start** or `udt bridge`. In the app choose a Wi-Fi ELM327 and
enter the computer's address and the port (35000 by default).

- If the car speaks OBD-II itself, requests pass straight through.
- If not (Микас, Январь, KW1281), the program builds OBD-II answers from the
  control unit's values: coolant temperature → PID 05, engine speed → PID 0C,
  voltage → PID 42 and so on — from the `obd` field of the description.
- The number of codes and the MIL go through PID 01; mode 04 clears codes.
- Codes without an SAE equivalent (such as the three-digit Микас codes) are
  not sent in mode 03 — only this program shows them.
