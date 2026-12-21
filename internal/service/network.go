package service

import (
	"context"
	"slices"

	"github.com/spiffa/spiffa/internal/links"
)

// mayOpen refuses a folder that a request names on the network (links.OnNetwork)
// and that Spiffa does not know: whoever can make a request, such as a web
// page that found a way to, would otherwise have Windows log this user in to
// a machine of their choice, or git run on what is there. It compares names,
// and opens nothing that was not allowed before: SPIFFA_ROOTS, and each known
// project's folders, its checkouts and the roots the owner allowed it
// (foldersOf). The owner makes a folder there known with spiffa project add
// (AddProject), which neither a page of another site nor an agent can.
func (s *Service) mayOpen(ctx context.Context, folder string) error {
	if !links.OnNetwork(folder) {
		return nil
	}
	inside := func(known []string) bool {
		return slices.ContainsFunc(known, func(dir string) bool { return links.Inside(dir, folder) })
	}
	if inside(s.cfg.Roots) {
		return nil
	}
	projects, err := s.st.Projects(ctx)
	if err != nil {
		return err
	}
	for _, p := range projects {
		if inside([]string{p.ID, p.Main}) {
			return nil
		}
	}
	for _, p := range projects {
		f, err := s.foldersOf(ctx, p.ID)
		if err != nil {
			return err
		}
		if inside(f.allowed) {
			return nil
		}
	}
	return forbiddenf("%s is on the network, and no folder Spiffa knows: the owner runs spiffa project add %s once, in a terminal, or names it in SPIFFA_ROOTS", folder, folder)
}

// checkoutNamed is checkoutAt for a folder that a request names (mayOpen).
func (s *Service) checkoutNamed(ctx context.Context, folder string) (checkout, error) {
	if err := s.mayOpen(ctx, folder); err != nil {
		return checkout{}, err
	}
	return checkoutAt(ctx, folder)
}

// projectNamed is projectOf for a folder that a request names (mayOpen).
func (s *Service) projectNamed(ctx context.Context, folder string) (string, error) {
	if err := s.mayOpen(ctx, folder); err != nil {
		return "", err
	}
	return projectOf(ctx, folder)
}
