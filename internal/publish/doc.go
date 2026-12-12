// Package publish runs the builds of the site of a store (4.3, 4.4). The operations that publish, the changes of the
// state of an entry (6.7), are those of internal/edit: Editor.Publish, Unpublish, Archive, Schedule and
// PublishScheduled. A Publisher follows the operations of its Editor and builds the site with internal/build, one build
// at a time, from a snapshot of the store (Snapshot), after those that change what is published; its scheduler calls
// Editor.PublishScheduled when a schedule is due.
package publish
