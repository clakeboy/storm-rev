package storm

import (
	"fmt"
	"testing"
	"time"
)

// BenchmarkIndexWrite 对比全量重建、批量更新和单条同步更新的端到端耗时。
func BenchmarkIndexWrite(b *testing.B) {
	for _, mode := range []string{"Rebuild", "Bulk", "Single"} {
		b.Run(mode, func(b *testing.B) {
			db, cleanup := createDB(b)
			defer cleanup()
			rows := make([]durableOutboxUser, 3000)
			for i := range rows {
				rows[i] = durableOutboxUser{ID: i + 1, Name: fmt.Sprint(i)}
			}
			if err := db.SaveAll(rows); err != nil {
				b.Fatal(err)
			}
			if mode == "Single" {
				rows = rows[:1]
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				var err error
				if mode == "Rebuild" {
					err = db.ReIndex(nil)
				} else {
					for j := range rows {
						rows[j].Name = fmt.Sprintf("%d-%d", i, j)
					}
					if mode == "Single" {
						err = db.Save(&rows[0])
					} else {
						err = db.SaveAll(rows)
					}
				}
				if err != nil {
					b.Fatal(err)
				}
			}
			b.StopTimer()
		})
	}
}

func BenchmarkFindWithIndex(b *testing.B) {
	db, cleanup := createDB(b)
	defer cleanup()

	var users []User
	for i := 0; i < 100; i++ {
		var w User

		if i%2 == 0 {
			w.Name = "John"
			w.Group = "Staff"
		} else {
			w.Name = "Jack"
			w.Group = "Admin"
		}
		err := db.Save(&w)
		if err != nil {
			b.Error(err)
		}
	}

	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		err := db.Find("Name", "John", &users)
		if err != nil {
			b.Error(err)
		}
	}
}

func BenchmarkFindWithoutIndex(b *testing.B) {
	db, cleanup := createDB(b)
	defer cleanup()

	var users []User
	for i := 0; i < 100; i++ {
		var w User

		if i%2 == 0 {
			w.Name = "John"
			w.Group = "Staff"
		} else {
			w.Name = "Jack"
			w.Group = "Admin"
		}
		err := db.Save(&w)
		if err != nil {
			b.Error(err)
		}
	}

	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		err := db.Find("Group", "Staff", &users)
		if err != nil {
			b.Error(err)
		}
	}
}

func BenchmarkOneWithIndex(b *testing.B) {
	db, cleanup := createDB(b)
	defer cleanup()

	var u User
	for i := 0; i < 100; i++ {
		w := User{Name: fmt.Sprintf("John%d", i), Group: fmt.Sprintf("Staff%d", i)}
		err := db.Save(&w)
		if err != nil {
			b.Error(err)
		}
	}

	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		err := db.One("Name", "John99", &u)
		if err != nil {
			b.Error(err)
		}
	}
}

func BenchmarkOneByID(b *testing.B) {
	db, cleanup := createDB(b)
	defer cleanup()

	type User struct {
		ID          int    `storm:"increment"`
		Name        string `storm:"index"`
		age         int
		DateOfBirth time.Time `storm:"index"`
		Group       string
		Slug        string `storm:"unique"`
	}

	var u User
	for i := 0; i < 100; i++ {
		w := User{Name: fmt.Sprintf("John%d", i), Group: fmt.Sprintf("Staff%d", i)}
		err := db.Save(&w)
		if err != nil {
			b.Error(err)
		}
	}

	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		err := db.One("ID", 99, &u)
		if err != nil {
			b.Error(err)
		}
	}
}

func BenchmarkOneWithoutIndex(b *testing.B) {
	db, cleanup := createDB(b)
	defer cleanup()

	var u User
	for i := 0; i < 100; i++ {
		w := User{Name: "John", Group: fmt.Sprintf("Staff%d", i)}
		err := db.Save(&w)
		if err != nil {
			b.Error(err)
		}
	}

	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		err := db.One("Group", "Staff99", &u)
		if err != nil {
			b.Error(err)
		}
	}
}

func BenchmarkSave(b *testing.B) {
	db, cleanup := createDB(b)
	defer cleanup()

	w := User{Name: "John"}
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		err := db.Save(&w)
		if err != nil {
			b.Error(err)
		}
	}
}

func BenchmarkSaveManyLoop(b *testing.B) {
	db, cleanup := createDB(b)
	defer cleanup()

	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		w := User{Name: "John"}
		err := db.Save(&w)
		if err != nil {
			b.Error(err)
		}
	}
}

func BenchmarkSaveAll(b *testing.B) {
	db, cleanup := createDB(b)
	defer cleanup()

	users := make([]User, b.N)
	for i := range users {
		users[i].Name = "John"
	}

	b.ResetTimer()
	err := db.SaveAll(users)
	if err != nil {
		b.Error(err)
	}
}
