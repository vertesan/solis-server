package smodel

import "time"

type ForumThread struct {
	ID      string `bson:"_id"`
	Author  string `bson:"author"`
	Title   string `bson:"title"`
	Updated int64  `bson:"updated"`
	Created int64  `bson:"created"`
	Replies int32  `bson:"replies"`
}
type ForumReply struct {
	ThreadID string `bson:"threadId"`
	Number   int32  `bson:"number"`
	Author   string `bson:"author"`
	PublicID string `bson:"publicId"`
	Name     string `bson:"name"`
	Content  string `bson:"content"`
	Created  int64  `bson:"created"`
	Likes    int32  `bson:"likes"`
	Deleted  bool   `bson:"deleted"`
}
type ForumEdge struct {
	ID       string     `bson:"_id"`
	Owner    string     `bson:"owner"`
	Kind     string     `bson:"kind"`
	Target   string     `bson:"target"`
	ThreadID string     `bson:"threadId,omitempty"`
	Reply    int32      `bson:"number,omitempty"`
	Active   bool       `bson:"active"`
	Updated  int64      `bson:"updated"`
	Expires  *time.Time `bson:"expires,omitempty"`
}
