#include <pthread.h>
#include <stdlib.h>
#include <string.h>
#include "Bridge.h"

// From tor_api.h, which has been the same for years.
typedef struct tor_main_configuration_t tor_main_configuration_t;
tor_main_configuration_t *tor_main_configuration_new(void);
int tor_main_configuration_set_command_line(tor_main_configuration_t *cfg, int argc, char *argv[]);
int tor_main_configuration_setup_control_socket(tor_main_configuration_t *cfg);
void tor_main_configuration_free(tor_main_configuration_t *cfg);
int tor_run_main(const tor_main_configuration_t *cfg);

struct run {
	tor_main_configuration_t *cfg;
	char *text, **argv;
};

static void done(struct run *r) {
	if (r->cfg) tor_main_configuration_free(r->cfg);
	free(r->argv);
	free(r->text);
	free(r);
}

static void *live(void *p) {
	struct run *r = p;
	pthread_setname_np("tor");
	tor_run_main(r->cfg);
	done(r);
	int size = 0;
	free(vhDown("tor.ended", NULL, 0, &size));
	return NULL;
}

int vhTorStart(const char *lines) {
	struct run *r = calloc(1, sizeof *r);
	if (!r) return -1;
	r->text = strdup(lines);
	int most = 2, argc = 0;
	for (const char *c = lines; *c; c++) most += *c == '\n';
	r->argv = calloc(most + 1, sizeof *r->argv);
	r->cfg = tor_main_configuration_new();
	int door = -1;
	if (r->text && r->argv && r->cfg) {
		r->argv[argc++] = "tor";
		for (char *rest = r->text, *one; (one = strsep(&rest, "\n"));) r->argv[argc++] = one;
		if (tor_main_configuration_set_command_line(r->cfg, argc, r->argv) == 0) door = tor_main_configuration_setup_control_socket(r->cfg);
	}
	pthread_t t;
	pthread_attr_t how;
	pthread_attr_init(&how);
	pthread_attr_setstacksize(&how, 8 << 20); // as much as when it is a program
	pthread_attr_setdetachstate(&how, PTHREAD_CREATE_DETACHED);
	if (door < 0 || pthread_create(&t, &how, live, r) != 0) {
		done(r);
		door = -1;
	}
	pthread_attr_destroy(&how);
	return door;
}
