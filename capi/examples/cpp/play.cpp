// lxt-play in C++ over lxt.hpp: a small game beside a panel of what the library
// reports. Its loop polls with a std::chrono timeout to the next frame.
// ../README.md has the keys and the playtest checklist.
#include <algorithm>
#include <array>
#include <atomic>
#include <chrono>
#include <cstdarg>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <span>
#include <string>
#include <string_view>
#include <vector>
#include "lxt.hpp"
#ifndef _WIN32
#include <cerrno>
#include <thread>
#include <csignal>
#include <sys/types.h>
#include <sys/wait.h>
#include <unistd.h>
#endif

namespace {

using Clock = std::chrono::steady_clock;
using Rgb = std::array<std::uint8_t, 3>;
using namespace std::chrono_literals;

constexpr int PANEL = 46; // the panel's columns, the gap before it among them
constexpr int SHOWN = 12; // event lines shown
constexpr int KEPT = 200; // event lines kept for the wheel to scroll back to
constexpr int Q = 16;     // positions are in sixteenths of a cell
constexpr int STEP_X = 8; // a held key's step a frame, across
constexpr int STEP_Y = 4; // and down, a cell being about twice as tall as wide
constexpr int DOTS = 5, FOES = 4;

constexpr Rgb BG{16, 18, 24}, TEXT{205, 210, 220}, DIM{120, 128, 145}, HEAD{255, 200, 90}, EDGE{90, 100, 130},
    PLAYER{255, 220, 80}, DOT{90, 220, 130}, FOE{240, 90, 90}, MARK{110, 170, 255}, PAL{196, 0, 0};
constexpr std::array FOE_SPEED{2, -3, 4, -1};
constexpr std::array<const char *, 4> MOUSE_NAMES{"none", "click", "drag", "motion"};
constexpr std::array MOUSE_MODES{LXT_MOUSE_MODE_NONE, LXT_MOUSE_MODE_CLICK, LXT_MOUSE_MODE_CLICK | LXT_MOUSE_MODE_DRAG,
                                 LXT_MOUSE_MODE_CLICK | LXT_MOUSE_MODE_DRAG | LXT_MOUSE_MODE_MOTION};
constexpr std::array<const char *, 4> COLORS{"256", "truecolor", "16", "none"};
constexpr std::array<const char *, 10> BUTTONS{"none",       "left", "middle",  "right",      "wheel_up",
                                               "wheel_down", "back", "forward", "wheel_left", "wheel_right"};
constexpr std::array<const char *, 5> MOUSE_ACTIONS{"none", "press", "release", "move", "drag"};
constexpr std::array<const char *, 3> KEY_ACTIONS{"press", "repeat", "release"};
constexpr std::array<const char *, 5> SOURCES{"none", "console", "protocol", "?", "host"};
constexpr std::array<const char *, 4> CODES{"LXT_OK", "LXT_EFAIL", "LXT_EINVAL", "LXT_EFORK"}; // by -rc
constexpr std::array<const char *, 17> KEYS{"none", "rune",  "escape", "enter",   "tab",       "backtab",
                                            "backspace", "delete", "up", "down", "left", "right", "home",
                                            "end",  "page_up", "page_down", "insert"};
constexpr std::array<const char *, 6> CTRL_KEYS{"ctrl_space",         "ctrl_backslash", "ctrl_bracket_left",
                                                "ctrl_bracket_right", "ctrl_caret",     "ctrl_underscore"};
constexpr std::array<char32_t, 6> TEST_RUNES{0x41, 0x253C, 0x4E2D, 0x1F600, 0x301, 0x7};
struct Sample {
	const char *name;
	std::uint16_t attrs;
};
constexpr std::array<Sample, 8> SAMPLES{{{"bold", LXT_ATTR_BOLD},
                                         {"dim", LXT_ATTR_DIM},
                                         {"ital", LXT_ATTR_ITALIC},
                                         {"undr", LXT_ATTR_UNDERLINE},
                                         {"blnk", LXT_ATTR_BLINK},
                                         {"rvrs", LXT_ATTR_REVERSE},
                                         {"p196", LXT_ATTR_FG256},
                                         {"dflt", LXT_ATTR_FG_DEFAULT | LXT_ATTR_BG_DEFAULT}}};

template <std::size_t N> const char *name(const std::array<const char *, N> &table, std::size_t i) {
	return i < N ? table[i] : "?";
}

int tri(unsigned v) { return (v & 511) < 256 ? static_cast<int>(v & 511) : 511 - static_cast<int>(v & 511); }

class Play {
  public:
	explicit Play(int mode) : t_(mode) {}

	int run(int fps) {
		if (!t_.valid())
			return std::fprintf(stderr, "lxt-play: no terminal\n"), 1;
		t_.on_resize([this](int, int) { hooks_.fetch_add(1); }); // before init, so no resize goes uncounted
		std::fflush(stdout);
		if (t_.init() != LXT_OK)
			return std::fprintf(stderr, "lxt-play: %s\n", std::string(t_.error()).c_str()), 1;
		int cols = 0, rows = 0;
		if (t_.size(cols, rows) != LXT_OK)
			return std::fprintf(stderr, "lxt-play: %s\n", std::string(t_.error()).c_str()), 1;
		color_ = t_.color_mode();
		px_ = (cols - PANEL) / 2 * Q, py_ = rows / 2 * Q;
		resize(cols, rows);

		const auto period = std::chrono::nanoseconds(std::chrono::seconds(1)) / fps;
		auto now = Clock::now(), next = now;
		second_ = now;
		std::array<lxt::Event, 64> events{};
		while (!quit_) {
			now = Clock::now();
			bool stress = now < stress_until_;
			auto wait = stress || next <= now ? 0ns : std::chrono::duration_cast<std::chrono::nanoseconds>(next - now);
			int n = t_.poll(events, wait);
			for (int i = 0; i < n; i++)
				handle(events[i]);
			if (n < 0)
				quit_ = true, err_ = "poll: " + std::string(t_.error());
			now = Clock::now();
			if (!quit_ && (stress || now >= next)) {
				frame(now, stress);
				next = !stress && next + period > now ? next + period : now + period;
			}
		}

		t_.fini();
		std::printf("lxt-play C++: %llu frames, %d resizes, %ld hook calls\n", frames_, resizes_, hooks_.load());
		if (!err_.empty())
			return std::fprintf(stderr, "lxt-play: %s\n", err_.c_str()), 1;
		return 0;
	}

  private:
	std::atomic<long> hooks_{0}; // before t_, which outlives no call of its hook
	lxt::Terminal t_;
	int cols_ = 0, rows_ = 0, color_ = 0;
	bool quit_ = false;
	std::vector<lxt::Cell> cells_;
	int px_ = 0, py_ = 0;   // the player, in sixteenths
	unsigned held_ = 0;     // movement keys held down, a bit each
	bool releases_ = false; // the terminal reports releases
	std::array<std::array<int, 2>, DOTS> dots_{}; // at 0, off the field, until a resize places them
	std::array<std::array<int, 2>, FOES> foes_{}; // a foe's x is in sixteenths
	std::array<int, 2> mark_{};
	int score_ = 0, hits_ = 0, mouse_ = 0, resizes_ = 0, fps_ = 0;
	bool want_ = false, paste_ = false, focus_ = false, cursor_ = false, runes_ = false;
	std::string keys_ = "presses", err_;
	const char *focused_ = "off";
	unsigned long long frames_ = 0, second_frames_ = 0, stress_frames_ = 0;
	Clock::time_point second_, stress_until_;
	std::chrono::nanoseconds blocked_{}, peak_{}, peak_now_{};
	unsigned phase_ = 0, rng_ = 0x9E3779B9u;
	std::array<std::string, KEPT> lines_;
	int head_ = 0, count_ = 0, scroll_ = 0;

	unsigned rnd(unsigned n) {
		rng_ ^= rng_ << 13, rng_ ^= rng_ >> 17, rng_ ^= rng_ << 5;
		return rng_ % n;
	}

	void add_line(std::string_view s) {
		head_ = (head_ + 1) % KEPT;
		lines_[head_].assign(s);
		if (count_ < KEPT)
			count_++;
		if (scroll_ > 0 && scroll_ < count_ - SHOWN)
			scroll_++; // a view scrolled back stays on its lines
	}

	void note(const char *fmt, ...) {
		char s[48] = "* ";
		va_list ap;
		va_start(ap, fmt);
		std::vsnprintf(s + 2, sizeof s - 2, fmt, ap);
		va_end(ap);
		add_line(s);
	}

	// check notes a call that failed, with why
	int check(int rc, const char *call) {
		if (rc < 0)
			note("%s: %s", call, rc == LXT_EFAIL ? std::string(t_.error()).c_str() : name(CODES, -rc));
		return rc;
	}

	static std::string key_name(const lxt::Event &e) {
		char s[24];
		int k = e.key;
		if (k == LXT_KEY_RUNE && e.rune >= 0x20 && e.rune < 0x7f)
			std::snprintf(s, sizeof s, "rune '%c'", static_cast<char>(e.rune));
		else if (k == LXT_KEY_RUNE)
			std::snprintf(s, sizeof s, "rune U+%04X", static_cast<unsigned>(e.rune));
		else if (k <= LXT_KEY_INSERT)
			return KEYS[k];
		else if (k <= LXT_KEY_F12)
			std::snprintf(s, sizeof s, "f%d", k - LXT_KEY_F1 + 1);
		else if (k <= LXT_KEY_CTRL_Z)
			std::snprintf(s, sizeof s, "ctrl_%c", 'a' + k - LXT_KEY_CTRL_A);
		else
			return name(CTRL_KEYS, k - LXT_KEY_CTRL_SPACE);
		return s;
	}

	// describe writes every field an event carries in one line
	static std::string describe(const lxt::Event &e) {
		char s[96], m[4] = {e.mods & LXT_MOD_CTRL ? 'C' : '-', e.mods & LXT_MOD_ALT ? 'A' : '-',
		                    e.mods & LXT_MOD_SHIFT ? 'S' : '-', 0};
		switch (e.type) {
		case LXT_EVENT_KEY:
			std::snprintf(s, sizeof s, "key %s %s %s%s", key_name(e).c_str(), m, name(KEY_ACTIONS, e.action),
			              e.flags & LXT_FLAG_LOST ? " lost" : "");
			break;
		case LXT_EVENT_MOUSE:
			std::snprintf(s, sizeof s, "mouse %d,%d %s %s %s%s", static_cast<int>(e.x), static_cast<int>(e.y),
			              name(BUTTONS, e.mouse_button), name(MOUSE_ACTIONS, e.mouse_action), m,
			              e.flags & LXT_FLAG_TOUCH ? " touch" : "");
			break;
		case LXT_EVENT_RESIZE: std::snprintf(s, sizeof s, "resize %dx%d", static_cast<int>(e.x), static_cast<int>(e.y)); break;
		case LXT_EVENT_PASTE: {
			std::string first(lxt::text(e).substr(0, 20));
			for (char &c : first)
				c = c >= 0x20 && c < 0x7f ? c : '.';
			std::snprintf(s, sizeof s, "paste %u \"%s\"", static_cast<unsigned>(e.text_len), first.c_str());
			break;
		}
		case LXT_EVENT_FOCUS: std::snprintf(s, sizeof s, "focus %s", e.flags & LXT_FLAG_FOCUSED ? "in" : "out"); break;
		case LXT_EVENT_KEY_REPORT:
			std::snprintf(s, sizeof s, "report %s %s", e.report == LXT_KEY_REPORT_RELEASES ? "releases" : "presses",
			              name(SOURCES, e.source));
			break;
		case LXT_EVENT_ERROR: return "error " + std::string(lxt::text(e));
		case LXT_EVENT_CLOSED: return "closed";
		default: std::snprintf(s, sizeof s, "event %d", e.type);
		}
		return s;
	}

	int field_w() const { return cols_ - PANEL; }
	bool playable() const { return field_w() >= 8 && rows_ >= 6; }
	bool inside(int x, int y) const { return x >= 1 && x <= field_w() - 2 && y >= 1 && y <= rows_ - 2; }

	void clamp_player() {
		px_ = std::clamp(px_, Q, (field_w() - 2) * Q + Q - 1);
		py_ = std::clamp(py_, Q, (rows_ - 2) * Q + Q - 1);
	}

	void place_dot(int i) {
		for (int tries = 0; tries < 100; tries++) {
			int x = 1 + static_cast<int>(rnd(static_cast<unsigned>(field_w() - 2)));
			int y = 1 + static_cast<int>(rnd(static_cast<unsigned>(rows_ - 2)));
			bool taken = x == px_ / Q && y == py_ / Q;
			for (int j = 0; j < DOTS; j++)
				taken |= j != i && dots_[j] == std::array{x, y};
			if (!taken) {
				dots_[i] = {x, y};
				return;
			}
		}
	}

	// spawn_foe starts foe i on a row, at the edge it enters from or anywhere
	void spawn_foe(int i, bool edge) {
		int w = field_w() - 2;
		foes_[i][1] = 1 + static_cast<int>(rnd(static_cast<unsigned>(rows_ - 2)));
		foes_[i][0] = edge ? (FOE_SPEED[i] > 0 ? Q : w * Q + Q - 1) : (1 + static_cast<int>(rnd(static_cast<unsigned>(w)))) * Q;
	}

	// resize takes the new size and puts what the field lost back inside it
	void resize(int cols, int rows) {
		cols_ = cols, rows_ = rows;
		cells_.resize(static_cast<std::size_t>(std::max(cols, 1)) * static_cast<std::size_t>(std::max(rows, 1)));
		if (!playable())
			return;
		clamp_player();
		for (int i = 0; i < DOTS; i++)
			if (!inside(dots_[i][0], dots_[i][1]))
				place_dot(i);
		for (int i = 0; i < FOES; i++)
			if (!inside(foes_[i][0] / Q, foes_[i][1]))
				spawn_foe(i, false);
	}

	// step moves the player by the keys in held: up 0x11, down 0x22, left 0x44, right 0x88
	void step(unsigned held, int sx, int sy) {
		if (!playable())
			return;
		px_ += ((held & 0x88) != 0) * sx - ((held & 0x44) != 0) * sx;
		py_ += ((held & 0x22) != 0) * sy - ((held & 0x11) != 0) * sy;
		clamp_player();
	}

	// move_bit is a movement key's bit: the arrows up, down, left and right, then w, s, a and d
	static int move_bit(const lxt::Event &e) {
		if (e.key >= LXT_KEY_UP && e.key <= LXT_KEY_RIGHT)
			return e.key - LXT_KEY_UP;
		auto at = std::string_view("wsad").find(static_cast<char>(e.rune));
		return e.key == LXT_KEY_RUNE && e.rune > 0 && e.rune < 0x80 && at != std::string_view::npos ? 4 + static_cast<int>(at)
		                                                                                            : -1;
	}

	void suspend() {
		if (check(t_.suspend(), "suspend") == LXT_OK)
			note("suspend: back");
	}

	// fork_child forks a child that asks the library for the size and exits with
	// what it returned, and waits two seconds for it, killing it should it hang
	void fork_child() {
#ifdef _WIN32
		note("fork: none on Windows");
#else
		int st = 0;
		bool ended = false;
		pid_t pid = fork();
		if (pid == 0) {
			int cols, rows;
			_exit(t_.size(cols, rows) & 0xff);
		}
		for (int i = 0; i < 200 && pid > 0 && !ended; i++)
			std::this_thread::sleep_for(10ms), ended = waitpid(pid, &st, WNOHANG) == pid;
		int rc = static_cast<signed char>(WEXITSTATUS(st)); // the exit status, a byte
		if (pid < 0)
			note("fork: %s", std::strerror(errno));
		else if (!ended)
			kill(pid, SIGKILL), waitpid(pid, &st, 0), note("fork: the child hung and was killed");
		else if (WIFSIGNALED(st))
			note("fork: the child died of signal %d", WTERMSIG(st));
		else
			note("fork: child's size returned %d %s", rc, name(CODES, -rc));
#endif
	}

	void command(const lxt::Event &e) {
		if (e.key == LXT_KEY_ESCAPE)
			quit_ = true;
		if (e.key == LXT_KEY_CTRL_Z)
			suspend();
		if (e.key != LXT_KEY_RUNE)
			return;
		switch (e.rune) {
		case 'q': quit_ = true; break;
		case 'r':
			want_ = !want_;
			keys_ = want_ ? "asking for releases" : "asking for presses";
			check(want_ ? t_.set_key_report(LXT_KEY_REPORT_RELEASES, LXT_KEY_SOURCE_CONSOLE | LXT_KEY_SOURCE_PROTOCOL)
			            : t_.set_key_report(LXT_KEY_REPORT_PRESSES, 0),
			      "set_key_report");
			break;
		case 'm': check(t_.set_mouse(MOUSE_MODES[mouse_ = (mouse_ + 1) % 4]), "set_mouse"); break;
		case 'v': check(t_.set_paste(paste_ = !paste_), "set_paste"); break;
		case 'f':
			check(t_.set_focus(focus_ = !focus_), "set_focus");
			focused_ = focus_ ? "on" : "off";
			break;
		case 'c': check(t_.show_cursor(cursor_ = !cursor_), "show_cursor"); break;
		case 'S': check(t_.sync(), "sync"); break;
		case 't': stress_until_ = Clock::now() + 3s; break;
		case 'z': suspend(); break;
		case 'u': runes_ = !runes_; break;
		case 'e': lxt_emergency_reset(), std::exit(3); // the Terminal is never destroyed: no fini
		case 'k': fork_child(); break;
		}
	}

	// mouse scrolls the log by the wheel, one line a step, and marks a click
	void mouse(const lxt::Event &e) {
		int most = std::max(count_ - SHOWN, 0);
		if (e.mouse_button == LXT_MOUSE_BTN_WHEEL_UP)
			scroll_ = std::min(scroll_ + 1 + (scroll_ == 0), most); // past its own line
		if (e.mouse_button == LXT_MOUSE_BTN_WHEEL_DOWN && scroll_ > 0)
			scroll_--;
		if ((e.mouse_action == LXT_MOUSE_ACTION_PRESS || e.mouse_action == LXT_MOUSE_ACTION_DRAG) &&
		    e.mouse_button >= LXT_MOUSE_BTN_LEFT && e.mouse_button <= LXT_MOUSE_BTN_RIGHT && inside(e.x, e.y))
			mark_ = {e.x, e.y};
	}

	// handle logs an event, a wheel step only at the log's end, and acts on it
	void handle(const lxt::Event &e) {
		bool wheel = e.type == LXT_EVENT_MOUSE &&
		             (e.mouse_button == LXT_MOUSE_BTN_WHEEL_UP || e.mouse_button == LXT_MOUSE_BTN_WHEEL_DOWN);
		if (!wheel || scroll_ == 0)
			add_line(describe(e));
		switch (e.type) {
		case LXT_EVENT_RESIZE:
			resizes_++;
			resize(e.x, e.y);
			break;
		case LXT_EVENT_KEY_REPORT:
			releases_ = e.report == LXT_KEY_REPORT_RELEASES, held_ = 0;
			keys_ = std::string(releases_ ? "releases" : "presses") + (e.source ? " from " : "") +
			        (e.source ? name(SOURCES, e.source) : "");
			break;
		case LXT_EVENT_FOCUS: focused_ = e.flags & LXT_FLAG_FOCUSED ? "in" : "out"; break;
		case LXT_EVENT_MOUSE: mouse(e); break;
		case LXT_EVENT_ERROR:
			err_ = lxt::text(e), quit_ = true;
			break;
		case LXT_EVENT_CLOSED: quit_ = true; break;
		case LXT_EVENT_KEY: {
			int bit = move_bit(e);
			if (bit < 0 && e.action == LXT_KEY_PRESS)
				command(e);
			else if (bit >= 0 && releases_ && e.action != LXT_KEY_REPEAT)
				held_ = e.action == LXT_KEY_PRESS ? held_ | 1u << bit : held_ & ~(1u << bit);
			else if (bit >= 0 && !releases_ && e.action != LXT_KEY_RELEASE)
				step(1u << bit, Q, Q);
		}
		}
	}

	// update moves what moves a frame: the keys held, the foes, and what touches
	void update() {
		if (!playable())
			return;
		if (releases_)
			step(held_, STEP_X, STEP_Y);
		std::array at{px_ / Q, py_ / Q};
		for (int i = 0; i < DOTS; i++)
			if (dots_[i] == at)
				score_++, place_dot(i);
		for (int i = 0; i < FOES; i++) {
			foes_[i][0] += FOE_SPEED[i];
			if (!inside(foes_[i][0] / Q, foes_[i][1]))
				spawn_foe(i, true);
			if (std::array{foes_[i][0] / Q, foes_[i][1]} == at)
				score_ = 0, hits_++, spawn_foe(i, true);
		}
	}

	void put(int x, int y, char32_t r, const Rgb &fg, std::uint16_t attrs) {
		if (x < 0 || y < 0 || x >= cols_ || y >= rows_)
			return;
		lxt::Cell &c = cells_[static_cast<std::size_t>(y * cols_ + x)];
		c.rune = r, c.attrs = attrs;
		std::memcpy(c.fg, fg.data(), 3);
	}

	// text draws ASCII, anything else as '?', and returns the column after it
	int text(int x, int y, std::string_view s, const Rgb &fg, std::uint16_t attrs = 0) {
		for (char c : s)
			put(x++, y, c >= 0x20 && c < 0x7f ? static_cast<char32_t>(c) : U'?', fg, attrs);
		return x;
	}

	// row draws a line of the panel, formatted
	void row(int y, const Rgb &fg, const char *fmt, ...) {
		char s[96];
		va_list ap;
		va_start(ap, fmt);
		std::vsnprintf(s, sizeof s, fmt, ap);
		va_end(ap);
		text(cols_ > PANEL ? cols_ - PANEL + 1 : 1, y, s, fg);
	}

	void draw(bool stress) {
		for (int y = 0; y < rows_; y++)
			for (int x = 0; x < cols_; x++) {
				lxt::Cell &c = cells_[static_cast<std::size_t>(y * cols_ + x)];
				auto u = static_cast<unsigned>(x), v = static_cast<unsigned>(y);
				c = lxt::Cell{' ', {TEXT[0], TEXT[1], TEXT[2]}, {BG[0], BG[1], BG[2]}, 0};
				if (stress) // every cell another color each frame
					c.bg[0] = static_cast<std::uint8_t>(tri(u * 4 + phase_ * 6)),
					c.bg[1] = static_cast<std::uint8_t>(tri(v * 8 + phase_ * 4) / 3),
					c.bg[2] = static_cast<std::uint8_t>(40 + tri((u + v) * 3 + phase_ * 2) / 4);
			}
		int w = field_w(), x = std::max(w, 0) + 1;
		if (playable()) {
			for (int i = 1; i < w - 1; i++)
				put(i, 0, U'\u2500', EDGE, 0), put(i, rows_ - 1, U'\u2500', EDGE, 0);
			for (int i = 1; i < rows_ - 1; i++)
				put(0, i, U'\u2502', EDGE, 0), put(w - 1, i, U'\u2502', EDGE, 0);
			put(0, 0, U'\u250C', EDGE, 0), put(w - 1, 0, U'\u2510', EDGE, 0);
			put(0, rows_ - 1, U'\u2514', EDGE, 0), put(w - 1, rows_ - 1, U'\u2518', EDGE, 0);
			for (auto &d : dots_)
				put(d[0], d[1], U'\u2022', DOT, 0);
			for (auto &f : foes_)
				put(f[0] / Q, f[1], U'\u25A0', FOE, 0);
			if (inside(mark_[0], mark_[1]))
				put(mark_[0], mark_[1], '+', MARK, LXT_ATTR_BOLD);
			put(px_ / Q, py_ / Q, '@', PLAYER, LXT_ATTR_BOLD);
		}

		text(x, 0, "lxt-play C++", HEAD, LXT_ATTR_BOLD);
		row(1, TEXT, "size %dx%d  color %s", cols_, rows_, name(COLORS, static_cast<std::size_t>(color_)));
		row(2, TEXT, "keys %s", keys_.c_str());
		row(3, TEXT, "mouse %s  paste %s  focus %s", MOUSE_NAMES[mouse_], paste_ ? "on" : "off", focused_);
		row(4, TEXT, "fps %d  flushed %llu%s", fps_, frames_, stress ? "  stress" : "");
		row(5, TEXT, "blocked %.1f ms  peak %.1f ms", blocked_.count() / 1e6, peak_.count() / 1e6);
		row(6, TEXT, "resizes %d  hook calls %ld", resizes_, hooks_.load());
		row(7, TEXT, "score %d  hits %d  cursor %s", score_, hits_, cursor_ ? "on" : "off");
		row(8, HEAD, scroll_ > 0 ? "events back %d" : "events", scroll_);
		for (int i = 0; i < SHOWN; i++)
			if (int age = scroll_ + SHOWN - 1 - i; age < count_)
				text(x, 9 + i, lines_[(head_ - age + KEPT) % KEPT], TEXT);
		if (runes_) {
			int end = text(x, 21, "runes", TEXT);
			for (char32_t r : TEST_RUNES) {
				char s[16];
				std::snprintf(s, sizeof s, " %X:", static_cast<unsigned>(r));
				end = text(end, 21, s, TEXT);
				put(end++, 21, lxt::cell_rune(r), TEXT, LXT_ATTR_REVERSE);
			}
			end = text(x, 22, "attrs", TEXT);
			for (const Sample &s : SAMPLES)
				end = text(text(end, 22, " ", TEXT), 22, s.name, s.attrs & LXT_ATTR_FG256 ? PAL : TEXT, s.attrs);
		} else {
			row(21, DIM, "q quit  r keys  m mouse  v paste  f focus");
			row(22, DIM, "c cursor  S sync  t stress  z suspend");
		}
		row(23, DIM, "u runes  e crash  k fork  arrows/wasd");
	}

	// frame moves the game a frame, draws it and hands it over, and keeps the counts
	void frame(Clock::time_point now, bool stress) {
		update();
		draw(stress);
		t_.flush(cells_, cols_, rows_);
		if (cursor_ && playable())
			t_.move_cursor(px_ / Q, py_ / Q);
		frames_++, second_frames_++;
		blocked_ = t_.blocked();
		peak_now_ = std::max(peak_now_, blocked_);
		if (now - second_ >= 1s) {
			auto ns = std::chrono::duration_cast<std::chrono::nanoseconds>(now - second_).count();
			fps_ = static_cast<int>(second_frames_ * 1000000000ull / static_cast<unsigned long long>(ns));
			peak_ = peak_now_, peak_now_ = {}, second_frames_ = 0, second_ = now;
		}
		if (stress)
			stress_frames_++, phase_++;
		else if (stress_frames_)
			note("stress: %llu frames in 3 s", stress_frames_), stress_frames_ = 0;
	}
};

int usage() {
	std::fprintf(stderr, "usage: lxt-play [--mode=detect|256|true|16|none] [--fps=N]\n");
	return 2;
}

} // namespace

int main(int argc, char **argv) {
	int mode = -1, fps = 60;
	constexpr std::array<std::string_view, 5> modes{"detect", "256", "true", "16", "none"}; // detect, then LXT_COLOR_MODE_*
	for (std::string_view a : std::span(argv + 1, static_cast<std::size_t>(argc - 1))) {
		if (a.starts_with("--fps=") && (fps = std::atoi(a.data() + 6)) >= 1 && fps <= 1000)
			continue;
		auto m = std::ranges::find(modes, a.starts_with("--mode=") ? a.substr(7) : "?") - modes.begin();
		if (m == std::ssize(modes))
			return usage();
		mode = static_cast<int>(m) - 1;
	}
	return Play(mode).run(fps);
}
