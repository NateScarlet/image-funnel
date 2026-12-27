package shared

import (
	"testing"

	"main/internal/enum"
)

func TestDirectoryOrderEnums(t *testing.T) {
	for _, value := range []struct {
		field     DirectoryOrderField
		direction OrderDirection
	}{
		{DirectoryOrderFieldNatural, OrderDirectionAsc},
		{DirectoryOrderFieldProgressiveLatestImageTime, OrderDirectionDesc},
	} {
		parsedField, err := enum.Parse[DirectoryOrderFieldMeta](value.field.String())
		if err != nil || parsedField != value.field {
			t.Fatalf("parse field %q = %v, %v", value.field, parsedField, err)
		}
		parsedDirection, err := enum.Parse[OrderDirectionMeta](value.direction.String())
		if err != nil || parsedDirection != value.direction {
			t.Fatalf("parse direction %q = %v, %v", value.direction, parsedDirection, err)
		}
	}
	if OrderDirectionAsc.Meta().Descending() {
		t.Fatal("ASC must not be descending")
	}
	if !OrderDirectionDesc.Meta().Descending() {
		t.Fatal("DESC must be descending")
	}
	if ReverseOrderDirection(OrderDirectionAsc) != OrderDirectionDesc {
		t.Fatal("ASC reversed must be DESC")
	}
	if ReverseOrderDirection(OrderDirectionDesc) != OrderDirectionAsc {
		t.Fatal("DESC reversed must be ASC")
	}
	if ReverseOrderDirection(OrderDirection{}) != (OrderDirection{}) {
		t.Fatal("unknown direction must stay unchanged for validation")
	}
	if _, err := enum.Parse[DirectoryOrderFieldMeta]("LATEST_IMAGE_TIME"); err == nil {
		t.Fatal("strict full sort field must not be registered")
	}
}
