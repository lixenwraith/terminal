// The shared library loaded at run time, as an FFI loads it: each call the
// arguments name resolves, and the library answers; freed and loaded again it is
// the one it was, with the terminal it held
#include <stdio.h>
#include "lxt.h"
#ifdef _WIN32
#include <windows.h>
#define LOAD(path) ((void *)LoadLibraryA(path))
#define SYMBOL(lib, name) ((void *)GetProcAddress((HMODULE)(lib), name))
#define FREED(lib) FreeLibrary((HMODULE)(lib))
#define WAIT(ms) Sleep(ms)
#else
#include <dlfcn.h>
#include <poll.h>
#define LOAD(path) dlopen(path, RTLD_NOW | RTLD_LOCAL)
#define SYMBOL(lib, name) dlsym(lib, name)
#define FREED(lib) (dlclose(lib) == 0)
#define WAIT(ms) poll(NULL, 0, ms)
#endif

int main(int argc, char **argv) {
	if (argc < 2)
		return fprintf(stderr, "usage: load LIBRARY CALL...\n"), 2;
	void *lib = LOAD(argv[1]);
	if (!lib)
		return fprintf(stderr, "%s does not load\n", argv[1]), 1;
	for (int i = 2; i < argc; i++)
		if (!SYMBOL(lib, argv[i]))
			return fprintf(stderr, "%s has no %s\n", argv[1], argv[i]), 1;

	uint32_t (*abi)(void) = (uint32_t (*)(void))SYMBOL(lib, "lxt_abi");
	lxt_terminal *(*make)(int) = (lxt_terminal * (*)(int)) SYMBOL(lib, "lxt_new");
	int32_t (*cell_rune)(int32_t) = (int32_t (*)(int32_t))SYMBOL(lib, "lxt_cell_rune");
	if (!abi || !make || !cell_rune)
		return fprintf(stderr, "a call is missing\n"), 1;
	if (abi() >> 16 != LXT_ABI_MAJOR)
		return fprintf(stderr, "ABI %u, this header's %d\n", (unsigned)(abi() >> 16), LXT_ABI_MAJOR), 1;
	lxt_terminal *t = make(-1);
	if (!t || cell_rune('a') != 'a')
		return fprintf(stderr, "the library does not answer\n"), 1;

	// Its threads run on from the load, over code a free must leave where it is
	if (!FREED(lib))
		return fprintf(stderr, "%s is not freed\n", argv[1]), 1;
	WAIT(300);
	if (!(lib = LOAD(argv[1])))
		return fprintf(stderr, "%s does not load again\n", argv[1]), 1;
	int (*color_mode)(lxt_terminal *) = (int (*)(lxt_terminal *))SYMBOL(lib, "lxt_color_mode");
	void (*release)(lxt_terminal *) = (void (*)(lxt_terminal *))SYMBOL(lib, "lxt_free");
	if (!color_mode || !release || color_mode(t) < 0)
		return fprintf(stderr, "%s is another once freed and loaded again\n", argv[1]), 1;
	release(t);
	puts("ok");
	return 0;
}
