package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/faiface/beep"
	"github.com/faiface/beep/mp3"
	"github.com/faiface/beep/speaker"
	"github.com/faiface/beep/wav"
	"github.com/gdamore/tcell/v2"
)

type Event struct {
	T float64 `json:"t"`
	S string  `json:"s"`
}

var (
	audioPath  = flag.String("audio", "", "путь к аудио (mp3/wav)")
	timingPath = flag.String("timing", "", "путь к субтитрам (.vtt или .json)")
	fps        = flag.Int("fps", 20, "FPS анимации")
	lamps      []Lamp
	path       []Snow
)

func parseTimestamp(s string) float64 {
	parts := strings.Split(s, ":")
	if len(parts) != 3 {
		return 0
	}
	h, _ := strconv.ParseFloat(parts[0], 64)
	m, _ := strconv.ParseFloat(parts[1], 64)
	sec, _ := strconv.ParseFloat(parts[2], 64)
	return h*3600 + m*60 + sec
}

func parseVTT(path string) ([]Event, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	reTime := regexp.MustCompile(`^(\d{2}:\d{2}:\d{2}\.\d{3})\s*-->\s*(\d{2}:\d{2}:\d{2}\.\d{3})`)
	scanner := bufio.NewScanner(f)
	var events []Event
	var current Event

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			if current.S != "" {
				events = append(events, current)
				current = Event{}
			}
			continue
		}
		if strings.HasPrefix(line, "WEBVTT") {
			continue
		}
		if reTime.MatchString(line) {
			m := reTime.FindStringSubmatch(line)
			current.T = parseTimestamp(m[1])
			continue
		}
		line = regexp.MustCompile(`<.*?>`).ReplaceAllString(line, "")
		if current.S == "" {
			current.S = line
		} else {
			current.S += " " + line
		}
	}
	if current.S != "" {
		events = append(events, current)
	}
	return events, nil
}

func loadTimings(path string) ([]Event, error) {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".vtt":
		return parseVTT(path)
	case ".json":
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		var ev []Event
		if err := json.NewDecoder(f).Decode(&ev); err != nil {
			return nil, err
		}
		return ev, nil
	default:
		return nil, fmt.Errorf("неподдерживаемый формат субтитров: %s", ext)
	}
}

func openAudio(path string) (beep.StreamSeekCloser, beep.Format, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, beep.Format{}, err
	}
	streamer, format, err := mp3.Decode(f)
	if err == nil {
		return streamer, format, nil
	}
	_ = f.Close()
	f2, err2 := os.Open(path)
	if err2 != nil {
		return nil, beep.Format{}, err
	}
	streamer2, format2, err3 := wav.Decode(f2)
	if err3 != nil {
		_ = f2.Close()
		return nil, beep.Format{}, fmt.Errorf("mp3: %v; wav: %v", err, err3)
	}
	return streamer2, format2, nil
}

func playAudio(streamer beep.StreamSeekCloser, format beep.Format, done chan bool) {
	speaker.Init(format.SampleRate, format.SampleRate.N(time.Second/10))
	speaker.Play(beep.Seq(streamer, beep.Callback(func() {
		done <- true
	})))
}

type Snow struct {
	X, Y int
}

type Lamp struct {
	X, Y  int
	Color tcell.Color
}

func makeTree(height int) []string {
	tree := []string{}
	for i := 0; i < height; i++ {
		width := i*2 + 1
		padding := height - i
		tree = append(tree, strings.Repeat(" ", padding)+strings.Repeat("*", width)+strings.Repeat(" ", padding))
	}
	for i := 0; i < 3; i++ {
		tree = append(tree, strings.Repeat(" ", height-2)+"***")
	}
	return tree
}

// makeGarlandPath — создаёт "змейку" пути гирлянды вдоль ветвей
func makeGarlandPath(tree []string, treeX, treeY int) []Snow {
	var path []Snow
	leftToRight := true
	for y := 0; y < len(tree)-3; y += 2 { // через каждые 2 строки
		line := tree[y]
		left, right := -1, -1
		for i, ch := range line {
			if ch == '*' {
				if left == -1 {
					left = i
				}
				right = i
			}
		}
		if left == -1 || right == -1 {
			continue
		}

		if leftToRight {
			for x := left; x <= right; x++ {
				path = append(path, Snow{X: treeX + x, Y: treeY + y})
			}
		} else {
			for x := right; x >= left; x-- {
				path = append(path, Snow{X: treeX + x, Y: treeY + y})
			}
		}
		leftToRight = !leftToRight
	}
	return path
}

// makeGarland — создаёт сами лампочки на основе пути
func makeGarland(path []Snow, trueColor bool, r *rand.Rand, count int) []Lamp {
	var lamps []Lamp
	for i := 0; i < count && len(path) > 0; i++ {
		p := path[r.Intn(len(path))]
		var c tcell.Color
		if trueColor {
			c = tcell.NewRGBColor(int32(r.Intn(255)), int32(r.Intn(255)), int32(r.Intn(255)))
		} else {
			colors := []tcell.Color{tcell.ColorRed, tcell.ColorYellow, tcell.ColorBlue, tcell.ColorFuchsia}
			c = colors[r.Intn(len(colors))]
		}
		lamps = append(lamps, Lamp{X: p.X, Y: p.Y, Color: c})
	}
	return lamps
}

// moveGarland — сдвигает лампочки вдоль пути
func moveGarland(lamps *[]Lamp, path []Snow) {
	if len(path) == 0 || len(*lamps) == 0 {
		return
	}
	for i := range *lamps {
		// найдём позицию лампочки в пути
		for pi, p := range path {
			if p.X == (*lamps)[i].X && p.Y == (*lamps)[i].Y {
				next := (pi + 1) % len(path)
				(*lamps)[i].X = path[next].X
				(*lamps)[i].Y = path[next].Y
				break
			}
		}
	}
}

// drawTree — теперь без гирлянды
func drawTree(screen tcell.Screen, startX, startY int, r *rand.Rand, tree []string, trueColor bool) {
	for y, line := range tree {
		for x, ch := range line {
			if ch == ' ' {
				continue
			}
			var c tcell.Color
			if trueColor {
				c = tcell.NewRGBColor(0, 120+r.Int31n(30), 0)
			} else {
				c = tcell.ColorGreen
			}
			style := tcell.StyleDefault.Foreground(c)
			screen.SetContent(startX+x, startY+y, ch, nil, style)
		}
	}
}

func main() {
	flag.Parse()
	if *audioPath == "" || *timingPath == "" {
		fmt.Println("Использование: go run main.go -audio song.mp3 -timing subs.vtt")
		return
	}

	events, err := loadTimings(*timingPath)
	if err != nil {
		fmt.Println("Ошибка чтения субтитров:", err)
		return
	}

	streamer, format, err := openAudio(*audioPath)
	if err != nil {
		fmt.Println("Ошибка аудио:", err)
		return
	}
	defer streamer.Close()

	done := make(chan bool)
	go playAudio(streamer, format, done)

	screen, err := tcell.NewScreen()
	if err != nil {
		panic(err)
	}
	if err := screen.Init(); err != nil {
		panic(err)
	}
	defer screen.Fini()
	screen.Clear()

	trueColor := screen.Colors() > 256
	inputStop := make(chan struct{})

	// Завершение по любой клавише
	go func() {
		for {
			ev := screen.PollEvent()
			switch e := ev.(type) {
			case *tcell.EventResize:
				screen.Sync() // пересинхронизация
			case *tcell.EventKey:
				if e.Key() == tcell.KeyEscape || e.Key() == tcell.KeyEnter || e.Key() == tcell.KeyCtrlC {
					close(inputStop)
					return
				}
			}
		}
	}()

	// На случай сигнала ОС
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)

	r := rand.New(rand.NewSource(time.Now().UnixNano()))
	ticker := time.NewTicker(time.Second / time.Duration(*fps))
	defer ticker.Stop()

	start := time.Now()
	currentLine := ""
	nextEvent := 0
	fadeIndex := 0
	fadeDuration := 800 * time.Millisecond
	lastUpdate := time.Now()

	frame := 0
	snowflakes := []Snow{}

loop:
	for {
		select {
		case <-ticker.C:
			frame++
			width, height := screen.Size()
			screen.Clear()

			// адаптация высоты ёлки
			maxTreeHeight := 20
			minTreeHeight := 8
			treeHeight := minTreeHeight + (height / 3)
			if treeHeight > maxTreeHeight {
				treeHeight = maxTreeHeight
			}
			tree := makeTree(treeHeight)

			// снег
			if len(snowflakes) == 0 {
				count := width / 2
				if count < 50 {
					count = 50
				}
				snowflakes = make([]Snow, count)
				for i := range snowflakes {
					snowflakes[i] = Snow{X: r.Intn(width), Y: r.Intn(height)}
				}
			}
			for i := range snowflakes {
				if r.Intn(100) < 10 {
					snowflakes[i].Y++
					if snowflakes[i].Y >= height {
						snowflakes[i].Y = 0
						snowflakes[i].X = r.Intn(width)
					}
				}
			}
			for _, s := range snowflakes {
				screen.SetContent(s.X, s.Y, '*', nil, tcell.StyleDefault)
			}

			// гирлянда + ёлка
			treeX := 5
			treeY := height - len(tree) - 2
			if treeY < 0 {
				treeY = 0
			}
			if frame == 1 || frame%50 == 0 || len(path) == 0 {
				path = makeGarlandPath(tree, treeX, treeY)
				lamps = makeGarland(path, trueColor, r, len(path)/6)
			}
			if frame%(2*(*fps)) == 0 { // гирлянда движется в 2 раза медленнее снега
				moveGarland(&lamps, path)
			}

			drawTree(screen, treeX, treeY, r, tree, trueColor)
			for _, l := range lamps {
				style := tcell.StyleDefault.Foreground(l.Color).Bold(true)
				screen.SetContent(l.X, l.Y, '●', nil, style)
			}

			// субтитры
			elapsed := time.Since(start).Seconds()
			if nextEvent < len(events) && elapsed >= events[nextEvent].T {
				currentLine = events[nextEvent].S
				fadeIndex = 0
				lastUpdate = time.Now()
				nextEvent++
			}

			runes := []rune(currentLine)
			progress := float64(time.Since(lastUpdate)) / float64(fadeDuration)
			fadeIndex = int(progress * float64(len(runes)))
			if fadeIndex > len(runes) {
				fadeIndex = len(runes)
			}
			visible := runes[:fadeIndex]

			x := (width - len(visible)) / 2
			y := height - len(tree) - 5
			if y < 1 {
				y = 1
			}
			style := tcell.StyleDefault.Foreground(tcell.ColorWhite).Bold(true)
			for i, r := range visible {
				if x+i >= 0 && x+i < width {
					screen.SetContent(x+i, y, r, nil, style)
				}
			}

			screen.Show()

		case <-inputStop:
			break loop
		case <-sig:
			break loop
		case <-done:
			break loop
		}
	}

	screen.Fini()
	fmt.Println("\n🎄 Программа завершена. Счастливого Рождества и весёлого Нового года! 🎅✨")
}
